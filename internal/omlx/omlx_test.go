package omlx

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeReady(t *testing.T, e Env, rev string) {
	t.Helper()
	for _, p := range []string{e.Bin(), filepath.Join(e.Model(), "config.json"), filepath.Join(e.Model(), "model.safetensors")} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m, _ := json.Marshal(marker{Requirements: requirementsHash(), ModelRevision: rev, Created: time.Now()})
	if err := os.WriteFile(filepath.Join(e.Dir, markerName), m, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheck(t *testing.T) {
	if !Supported() {
		t.Skip("oMLX is Apple Silicon only")
	}
	e := Env{Dir: t.TempDir()}
	if err := e.Check(); !errors.Is(err, ErrNotReady) {
		t.Fatalf("empty: err = %v", err)
	}
	writeReady(t, e, "old-revision")
	if err := e.Check(); !errors.Is(err, ErrNotReady) || !strings.Contains(err.Error(), "版") {
		t.Fatalf("old revision: err = %v", err)
	}
	writeReady(t, e, ModelRevision)
	if err := e.Check(); err != nil {
		t.Fatalf("ready: err = %v", err)
	}
	if err := os.Remove(filepath.Join(e.Model(), "model.safetensors")); err != nil {
		t.Fatal(err)
	}
	if err := e.Check(); !errors.Is(err, ErrNotReady) {
		t.Fatalf("missing weights: err = %v", err)
	}
}

func TestLayoutStaysInsideDir(t *testing.T) {
	e := Env{Dir: filepath.Join(t.TempDir(), "sokki", "omlx")}
	for _, p := range []string{e.Bin(), e.Models(), e.Model(), e.Home(), e.Python()} {
		if !strings.HasPrefix(p, e.Dir+string(filepath.Separator)) {
			t.Errorf("%s is outside %s (oMLX must not use ~/.omlx)", p, e.Dir)
		}
	}
	if filepath.Base(e.Model()) != ModelID {
		t.Errorf("model dir %s must be named %s (oMLX uses it as the model ID)", e.Model(), ModelID)
	}
}

func TestRequirementsPinned(t *testing.T) {
	r := string(requirements)
	if !strings.Contains(r, "omlx @ https://github.com/jundot/omlx/archive/") || !strings.Contains(r, ".zip") {
		t.Fatalf("oMLX must be pinned to a commit archive:\n%s", r)
	}
}

// TestOverridesMatchOMLX checks the shape of overrides.txt. The commits must be
// the ones oMLX's pyproject.toml pins (update both together).
func TestOverridesMatchOMLX(t *testing.T) {
	want := map[string]bool{"mlx-lm": false, "mlx-embeddings": false, "mlx-vlm": false, "mlx-audio": false}
	for _, line := range strings.Split(string(overrides), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, url, ok := strings.Cut(line, " @ ")
		if !ok || !strings.HasPrefix(url, "https://github.com/") || !strings.HasSuffix(url, ".zip") || strings.Contains(url, "git+") {
			t.Fatalf("override must be a GitHub commit archive: %q", line)
		}
		commit := strings.TrimSuffix(url[strings.LastIndex(url, "/")+1:], ".zip")
		if len(commit) != 40 {
			t.Fatalf("override must pin a full commit: %q", line)
		}
		if name == "mlx-lm" && !strings.Contains(mlxLMVersion, "+g"+commit[:9]) {
			t.Fatalf("mlxLMVersion %q must name the mlx-lm commit %s", mlxLMVersion, commit[:9])
		}
		if _, known := want[name]; !known {
			t.Fatalf("unexpected override %q", name)
		}
		want[name] = true
	}
	for name, seen := range want {
		if !seen {
			t.Errorf("missing override for %s (it would be fetched with git)", name)
		}
	}
}
