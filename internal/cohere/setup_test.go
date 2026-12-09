package cohere

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeReadyEnv(t *testing.T, e Env, m marker) {
	t.Helper()
	for _, p := range []string{e.Python(), e.FFmpeg(), filepath.Join(e.Model(), "config.json"), filepath.Join(e.Model(), "model.safetensors")} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(e.Dir, markerName), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultEnvUsesXDGDataHome(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	e, err := DefaultEnv()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "sokki", "cohere"); e.Dir != want {
		t.Fatalf("Dir = %s, want %s", e.Dir, want)
	}
	if e.Python() != filepath.Join(e.Dir, "venv", "bin", "python") || e.Model() != filepath.Join(e.Dir, "model") {
		t.Fatalf("paths: %s %s", e.Python(), e.Model())
	}
}

func TestCheck(t *testing.T) {
	current := marker{Requirements: requirementsHash(), ModelRevision: ModelRevision, Created: time.Now()}
	cases := []struct {
		name  string
		setup func(e Env)
		ready bool
	}{
		{"empty", func(Env) {}, false},
		{"ready", func(e Env) { writeReadyEnv(t, e, current) }, true},
		{"old requirements", func(e Env) {
			m := current
			m.Requirements = "old"
			writeReadyEnv(t, e, m)
		}, false},
		{"old model", func(e Env) {
			m := current
			m.ModelRevision = "old"
			writeReadyEnv(t, e, m)
		}, false},
		{"weights missing", func(e Env) {
			writeReadyEnv(t, e, current)
			os.Remove(filepath.Join(e.Model(), "model.safetensors"))
		}, false},
		{"ffmpeg missing", func(e Env) {
			writeReadyEnv(t, e, current)
			os.Remove(e.FFmpeg())
		}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := Env{Dir: t.TempDir()}
			c.setup(e)
			err := e.Check()
			if c.ready && err != nil {
				t.Fatalf("準備済みのはず: %v", err)
			}
			if !c.ready && !errors.Is(err, ErrNotReady) {
				t.Fatalf("ErrNotReady のはず: %v", err)
			}
		})
	}
}
