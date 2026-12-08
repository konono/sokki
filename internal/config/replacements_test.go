package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/konono/sokki/internal/transcript"
)

func TestLoadReplacements(t *testing.T) {
	f := mustLoad(t, `
transcription:
  replacements:
    - from: "クバネティス"
      to: "Kubernetes"
    - from: "えーと、"
      to: ""
`)
	cfg := Default()
	f.Apply(&cfg)
	want := []transcript.Replacement{{From: "クバネティス", To: "Kubernetes"}, {From: "えーと、", To: ""}}
	if len(cfg.Replacements) != len(want) {
		t.Fatalf("replacements = %+v", cfg.Replacements)
	}
	for i := range want {
		if cfg.Replacements[i] != want[i] {
			t.Fatalf("replacements[%d] = %+v, want %+v", i, cfg.Replacements[i], want[i])
		}
	}
}

func TestLoadReplacementsRejects(t *testing.T) {
	cases := map[string]string{
		"missing to":    "transcription:\n  replacements:\n    - from: \"a\"\n",
		"missing from":  "transcription:\n  replacements:\n    - to: \"a\"\n",
		"blank from":    "transcription:\n  replacements:\n    - from: \" \"\n      to: \"a\"\n",
		"duplicate":     "transcription:\n  replacements:\n    - from: \"a\"\n      to: \"b\"\n    - from: \"a\"\n      to: \"c\"\n",
		"non-string to": "transcription:\n  replacements:\n    - from: \"a\"\n      to: 1\n",
		"unknown key":   "transcription:\n  replacements:\n    - from: \"a\"\n      to: \"b\"\n      regex: true\n",
		"null":          "transcription:\n  replacements:\n",
		"not a list":    "transcription:\n  replacements: \"a\"\n",
	}
	for name, body := range cases {
		path := filepath.Join(t.TempDir(), "c.yaml")
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path, true); err == nil {
			t.Errorf("%s: expected error", name)
		} else if name == "missing to" && !strings.Contains(err.Error(), `to: ""`) {
			t.Errorf("missing to: error should explain how to delete: %v", err)
		}
	}
}

func TestProfileReplacementsOverrideAndClear(t *testing.T) {
	path := writeConfig(t, `
transcription:
  replacements:
    - from: "a"
      to: "b"
profile:
  other:
    transcription:
      replacements:
        - from: "x"
          to: "y"
  none:
    transcription:
      replacements: []
`)
	f, err := Load(path, true)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]int{"": 1, "other": 1, "none": 0} {
		cfg := Default()
		if name == "" {
			f.Apply(&cfg)
		} else if err := f.ApplySelected(&cfg, name, path); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(cfg.Replacements) != want {
			t.Fatalf("profile %q: replacements = %+v, want %d", name, cfg.Replacements, want)
		}
		if name == "other" && cfg.Replacements[0].From != "x" {
			t.Fatalf("profile must replace inherited list: %+v", cfg.Replacements)
		}
	}
}
