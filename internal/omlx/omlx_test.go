package omlx

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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

// Leftover caches of stopped sokki processes and the old default location are
// removed; a running sokki's cache (and this process's) is kept.
func TestCleanCaches(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("oMLX is macOS only; the process check uses Signal(0), which Windows does not support")
	}
	e := Env{Dir: filepath.Join(t.TempDir(), "omlx")}
	mk := func(p string) {
		if err := os.MkdirAll(filepath.Join(p, "0"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	legacy := filepath.Join(e.Home(), "cache")
	dead := filepath.Join(e.sessionCaches(), "999999999-1234")
	junk := filepath.Join(e.sessionCaches(), "notapid")
	mine := filepath.Join(e.sessionCaches(), fmt.Sprintf("%d-5678", os.Getpid()))
	parent := filepath.Join(e.sessionCaches(), fmt.Sprintf("%d-9012", os.Getppid()))
	for _, p := range []string{legacy, dead, junk, mine, parent} {
		mk(p)
	}
	e.cleanCaches()
	for _, p := range []string{dead, junk} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s should be removed", p)
		}
	}
	// An older sokki may still be serving from the shared legacy cache.
	for _, p := range []string{legacy, mine, parent} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s should be kept: %v", p, err)
		}
	}
	if !e.removeLegacyCache() || e.removeLegacyCache() {
		t.Error("removeLegacyCache should remove the legacy cache once")
	}
	if !strings.HasPrefix(e.sessionCaches(), e.Home()+string(filepath.Separator)) {
		t.Errorf("session caches %s must stay under the managed home", e.sessionCaches())
	}
}
