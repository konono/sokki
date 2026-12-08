package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func reazonConfig(t *testing.T) Config {
	t.Helper()
	c := Default()
	c.Backend = BackendReazon
	c.ReazonModel = t.TempDir()
	return c
}

func TestValidateRecognitionReazon(t *testing.T) {
	c := reazonConfig(t)
	if err := c.ValidateRecognition(); err != nil {
		t.Fatalf("valid reazon config rejected: %v", err)
	}
	got, err := c.ResolveRecognitionModel()
	if err != nil || got != c.ReazonModel {
		t.Fatalf("ResolveRecognitionModel = %q, %v; want %q", got, err, c.ReazonModel)
	}
}

func TestValidateRecognitionReazonRejects(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*Config){
		"missing model":     func(c *Config) { c.ReazonModel = "" },
		"relative model":    func(c *Config) { c.ReazonModel = "models/rz" },
		"model not dir":     func(c *Config) { c.ReazonModel = file },
		"model not exist":   func(c *Config) { c.ReazonModel = filepath.Join(file, "nope") },
		"non-ja":            func(c *Config) { c.Language = "en" },
		"prompt":            func(c *Config) { c.InitialPrompt = "固有名詞" },
		"server url":        func(c *Config) { c.ServerURL = "http://127.0.0.1:8080" },
		"whisper model set": func(c *Config) { c.Model = "/x/ggml.bin" },
	}
	for name, mutate := range cases {
		c := reazonConfig(t)
		mutate(&c)
		if err := c.ValidateRecognition(); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestValidateRecognitionUnknownBackendListsReazon(t *testing.T) {
	c := Default()
	c.Backend = "nope"
	err := c.ValidateRecognition()
	if err == nil || !strings.Contains(err.Error(), "reazonspeech") {
		t.Fatalf("unknown backend error should list reazonspeech: %v", err)
	}
}

func TestLoadReazonModelFromYAML(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	body := "transcription:\n  backend: reazonspeech\n  reazon_model: \"/models/rz\"\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := Load(path, true)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Default()
	f.Apply(&cfg)
	if cfg.Backend != BackendReazon || cfg.ReazonModel != "/models/rz" {
		t.Fatalf("yaml not applied: backend=%q reazon_model=%q", cfg.Backend, cfg.ReazonModel)
	}
}
