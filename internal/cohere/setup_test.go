package cohere

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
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
	if runtime.GOOS == "windows" {
		t.Skip("Windows は LOCALAPPDATA を使う (TestDefaultEnvUsesLocalAppData)")
	}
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

func TestDefaultEnvUsesLocalAppData(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows だけ")
	}
	dir := t.TempDir()
	t.Setenv("LOCALAPPDATA", dir)
	e, err := DefaultEnv()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "sokki", "cohere"); e.Dir != want {
		t.Fatalf("Dir = %s, want %s", e.Dir, want)
	}
	if e.Python() != filepath.Join(e.Dir, "venv", "Scripts", "python.exe") || e.FFmpeg() != filepath.Join(e.Dir, "bin", "ffmpeg.exe") {
		t.Fatalf("paths: %s %s", e.Python(), e.FFmpeg())
	}
}

// CRLF で取り出したソースからビルドしても、準備済みの記録と一致する。
func TestRequirementsHashIgnoresLineEndings(t *testing.T) {
	want := requirementsHash()
	old := requirements
	t.Cleanup(func() { requirements = old })
	requirements = bytes.ReplaceAll(bytes.ReplaceAll(old, []byte("\r\n"), []byte("\n")), []byte("\n"), []byte("\r\n"))
	if got := requirementsHash(); got != want {
		t.Fatalf("CRLF で指紋が変わった: %s != %s", got, want)
	}
}
