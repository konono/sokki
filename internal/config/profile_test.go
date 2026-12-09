package config

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func resolveProfile(t *testing.T, file *File, name string) Config {
	t.Helper()
	selected, err := file.SelectProfile(name, "config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defaults := Default()
	return ResolveSelected(defaults, defaults, flag.NewFlagSet("sokki", flag.ContinueOnError), file, selected)
}

func TestBuiltinProfilesWithoutConfig(t *testing.T) {
	ja := resolveProfile(t, nil, "ja")
	if ja.Backend != BackendCohere || ja.Language != "ja" || ja.TranslateMode != "" || ja.FinalStrategy != FinalWhole {
		t.Fatalf("ja = backend %q lang %q translate %q strategy %q", ja.Backend, ja.Language, ja.TranslateMode, ja.FinalStrategy)
	}
	en := resolveProfile(t, nil, "en")
	if en.Backend != BackendCohere || en.Language != "en" || en.TranslateMode != "en-ja" || en.FinalStrategy != FinalWhole {
		t.Fatalf("en = backend %q lang %q translate %q strategy %q", en.Backend, en.Language, en.TranslateMode, en.FinalStrategy)
	}
	if err := en.ValidateTranslation(); err != nil {
		t.Fatalf("組み込みの en は翻訳の検証を通るべき: %v", err)
	}
}

func TestBuiltinJaOverridesRoot(t *testing.T) {
	file := mustLoad(t, "transcription:\n  backend: whisper\n  language: en\ntranslation:\n  mode: en-ja\noutput:\n  directory: /tmp/x\n")
	ja := resolveProfile(t, file, "ja")
	if ja.Backend != BackendCohere || ja.Language != "ja" || ja.TranslateMode != "" {
		t.Fatalf("ja = backend %q lang %q translate %q", ja.Backend, ja.Language, ja.TranslateMode)
	}
	if ja.OutputDir != "/tmp/x" {
		t.Fatalf("root の保存先を継承するべき: %q", ja.OutputDir)
	}
}

func TestBuiltinProfilesDropRootWhisperModel(t *testing.T) {
	file := mustLoad(t, "transcription:\n  backend: whisper\n  model: /tmp/ggml-model.bin\n")
	for _, name := range []string{"ja", "en"} {
		cfg := resolveProfile(t, file, name)
		if cfg.Backend != BackendCohere || cfg.Model != "" {
			t.Fatalf("%s: backend %q model %q", name, cfg.Backend, cfg.Model)
		}
		// 起動時は sokki setup の環境が埋める (app.UseManagedCohere)。
		env := t.TempDir()
		cfg.CoherePython, cfg.CohereModel = filepath.Join(env, "venv", "bin", "python"), filepath.Join(env, "model")
		if err := cfg.ValidateRecognitionSettings(); err != nil {
			t.Fatalf("%s: root の whisper モデルで Cohere が拒否された: %v", name, err)
		}
	}
}

func TestConfigProfileWinsOverBuiltin(t *testing.T) {
	file := mustLoad(t, "profile:\n  en:\n    transcription:\n      backend: whisper\n      language: en\n")
	en := resolveProfile(t, file, "en")
	if en.Backend != BackendWhisper || en.TranslateMode != "" {
		t.Fatalf("設定ファイルの en を使うべき: backend %q translate %q", en.Backend, en.TranslateMode)
	}
}

func TestUnknownProfileStillFails(t *testing.T) {
	if _, err := (*File)(nil).SelectProfile("nope", "config.yaml"); err == nil || !strings.Contains(err.Error(), "見つかりません") {
		t.Fatalf("err = %v", err)
	}
}

func TestListProfilesIncludesBuiltins(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "config.yaml")
	got, err := ListProfiles(missing, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != (Profile{"en", BuiltinProfilePath}) || got[1] != (Profile{"ja", BuiltinProfilePath}) {
		t.Fatalf("got %+v", got)
	}
	if err := os.WriteFile(missing, []byte("profile:\n  ja:\n    transcription:\n      language: ja\n  work:\n    output:\n      directory: w\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = ListProfiles(missing, true)
	if err != nil {
		t.Fatal(err)
	}
	want := []Profile{{"en", BuiltinProfilePath}, {"ja", missing}, {"work", missing}}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
}

func TestTranslationBackends(t *testing.T) {
	for _, c := range []struct {
		backend, lang string
		ok            bool
	}{
		{BackendCohere, "en", true},
		{BackendWhisper, "en", true},
		{BackendCohere, "ja", false},
		{BackendQwen, "en", false},
	} {
		cfg := Default()
		cfg.Backend, cfg.Language, cfg.TranslateMode = c.backend, c.lang, "en-ja"
		if err := cfg.ValidateTranslation(); (err == nil) != c.ok {
			t.Errorf("%s/%s: err = %v", c.backend, c.lang, err)
		}
	}
}
