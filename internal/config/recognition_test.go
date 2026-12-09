package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestValidateRecognitionUnknownBackendListsCohere(t *testing.T) {
	c := Default()
	c.Backend = "nope"
	err := c.ValidateRecognition()
	if err == nil || !strings.Contains(err.Error(), "cohere") {
		t.Fatalf("unknown backend error should list cohere: %v", err)
	}
}

// cohereConfig は検証を通る Cohere 設定 (実行可能な Python と最小のモデルディレクトリ) を作る。
func cohereConfig(t *testing.T) Config {
	t.Helper()
	dir := t.TempDir()
	python := filepath.Join(dir, "python")
	if runtime.GOOS == "windows" {
		python += ".exe" // Windows では存在すれば実行できるとみなす
	}
	if err := os.WriteFile(python, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	model := filepath.Join(dir, "model")
	if err := os.Mkdir(model, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"config.json": "{}", "model.safetensors": "x"} {
		if err := os.WriteFile(filepath.Join(model, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := Default()
	c.Backend = BackendCohere
	c.Language = "ja"
	c.CoherePython = python
	c.CohereModel = model
	return c
}

func TestValidateRecognitionCohere(t *testing.T) {
	for _, lang := range []string{"ja", "en"} {
		c := cohereConfig(t)
		c.Language = lang
		if err := c.ValidateRecognition(); err != nil {
			t.Fatalf("valid cohere config (%s) rejected: %v", lang, err)
		}
		got, err := c.ResolveRecognitionModel()
		if err != nil || got != c.CohereModel {
			t.Fatalf("ResolveRecognitionModel = %q, %v; want %q", got, err, c.CohereModel)
		}
	}
}

func TestValidateRecognitionCohereRejects(t *testing.T) {
	cases := map[string]func(*Config){
		"missing python":    func(c *Config) { c.CoherePython = "" },
		"missing model":     func(c *Config) { c.CohereModel = "" },
		"relative model":    func(c *Config) { c.CohereModel = "models/cohere" },
		"python missing":    func(c *Config) { _ = os.Remove(c.CoherePython) },
		"no config.json":    func(c *Config) { _ = os.Remove(filepath.Join(c.CohereModel, "config.json")) },
		"empty weights":     func(c *Config) { _ = os.WriteFile(filepath.Join(c.CohereModel, "model.safetensors"), nil, 0o644) },
		"unsupported lang":  func(c *Config) { c.Language = "zh" },
		"prompt":            func(c *Config) { c.InitialPrompt = "固有名詞" },
		"server url":        func(c *Config) { c.ServerURL = "http://127.0.0.1:8080" },
		"whisper model set": func(c *Config) { c.Model = "/x/ggml.bin" },
	}
	if runtime.GOOS != "windows" {
		// Windows のファイルには実行ビットが無いので、存在すれば実行できるとみなす。
		cases["python not exec"] = func(c *Config) { _ = os.Chmod(c.CoherePython, 0o644) }
	}
	for name, mutate := range cases {
		c := cohereConfig(t)
		mutate(&c)
		if err := c.ValidateRecognition(); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestLoadCohereFromYAML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := "transcription:\n  backend: cohere\n  cohere_python: \"/venv/bin/python\"\n  cohere_model: \"/models/cohere\"\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := Load(path, true)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Default()
	f.Apply(&cfg)
	if cfg.Backend != BackendCohere || cfg.CoherePython != "/venv/bin/python" || cfg.CohereModel != "/models/cohere" {
		t.Fatalf("yaml not applied: %+v", cfg)
	}
}

// whisper のモデルが無いときは、whisper が選ばれていることと既定 (Cohere) への戻し方を添える。
func TestResolveRecognitionModelWhisperMissingExplainsBackend(t *testing.T) {
	fakeHome(t)
	c := Default()
	c.Backend = BackendWhisper
	_, err := c.ResolveRecognitionModel()
	if err == nil {
		t.Fatal("モデルが無いのにエラーにならなかった")
	}
	for _, want := range []string{"ggml 形式の Whisper モデルが見つかりません", "transcription.backend: whisper", "既定の Cohere"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q が無い:\n%v", want, err)
		}
	}
}
