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

// Each server for a user model (translation.model_dir) gets its own model dir
// and settings home: two servers for same-named models in different places, or
// with different trust_remote_code, never touch each other, nor Gemma's home.
func TestPrepareRunIsolatesServers(t *testing.T) {
	if !Supported() {
		t.Skip("oMLX is Apple Silicon only")
	}
	e := Env{Dir: t.TempDir()}
	mk := func() string {
		d := filepath.Join(t.TempDir(), "plamo-3-translate-2b-MLX-4bit")
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		return d
	}
	a, b := Model{Dir: mk(), TrustRemoteCode: true}, Model{Dir: mk()}
	runA, err := e.prepareRun(a)
	if err != nil {
		t.Fatal(err)
	}
	runB, err := e.prepareRun(b)
	if err != nil {
		t.Fatal(err)
	}
	if runA == runB {
		t.Fatal("servers share a directory")
	}
	for _, c := range []struct {
		run   string
		m     Model
		trust bool
	}{{runA, a, true}, {runB, b, false}} {
		if got, err := os.Readlink(filepath.Join(c.run, "models", c.m.ID())); err != nil || got != c.m.Dir {
			t.Fatalf("link = %q, %v", got, err)
		}
		var doc struct {
			Version int                       `json:"version"`
			Models  map[string]map[string]any `json:"models"`
		}
		data, _ := os.ReadFile(filepath.Join(c.run, "home", "model_settings.json"))
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		if doc.Version != settingsVersion || len(doc.Models) != 1 || doc.Models[c.m.ID()]["trust_remote_code"] != c.trust {
			t.Fatalf("settings = %s", data)
		}
		if strings.HasPrefix(c.run, e.Home()+string(filepath.Separator)) {
			t.Fatalf("run %s must be apart from the managed home", c.run)
		}
	}
	if _, err := e.prepareRun(Model{Dir: "relative/plamo"}); err == nil {
		t.Fatal("relative dir: want error")
	}
}

// A run directory left by a sokki that is gone is removed at the next start;
// those of running processes (this one) stay.
func TestPrepareRunCleansStaleRuns(t *testing.T) {
	if !Supported() {
		t.Skip("oMLX is Apple Silicon only")
	}
	e := Env{Dir: t.TempDir()}
	dead := filepath.Join(e.userModels(), "999999999-abc")
	if err := os.MkdirAll(dead, 0o755); err != nil {
		t.Fatal(err)
	}
	d := filepath.Join(t.TempDir(), "m")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	mine, err := e.prepareRun(Model{Dir: d})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.prepareRun(Model{Dir: d}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dead); !os.IsNotExist(err) {
		t.Fatalf("stale run kept: %v", err)
	}
	if _, err := os.Stat(mine); err != nil {
		t.Fatalf("own run removed: %v", err)
	}
}

func TestCheckModelNeedsNumbaForPLaMo(t *testing.T) {
	if !Supported() {
		t.Skip("oMLX is Apple Silicon only")
	}
	e := Env{Dir: t.TempDir()}
	writeReady(t, e, ModelRevision)
	dir := filepath.Join(t.TempDir(), "plamo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	m := Model{Dir: dir}
	if err := e.CheckModel(m, false); err == nil || !strings.Contains(err.Error(), "config.json") {
		t.Fatalf("no config.json: err = %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := e.CheckModel(m, false); err != nil {
		t.Fatal(err)
	}
	if err := e.CheckModel(m, true); err == nil || !strings.Contains(err.Error(), "--plamo") {
		t.Fatalf("no numba: err = %v", err)
	}
	numba := filepath.Join(e.venv(), "lib", "python3.12", "site-packages", "numba", "__init__.py")
	if err := os.MkdirAll(filepath.Dir(numba), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(numba, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := e.CheckModel(m, true); err != nil {
		t.Fatal(err)
	}
}
