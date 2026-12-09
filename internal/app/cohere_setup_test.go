package app

import (
	"context"
	"strings"
	"testing"

	"github.com/konono/sokki/internal/config"
)

func TestUseManagedCohere(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	cfg := config.Default()
	env, managed, err := UseManagedCohere(&cfg)
	if err != nil || !managed {
		t.Fatalf("既定では管理環境を使うはず: %v %v", managed, err)
	}
	if cfg.CoherePython != env.Python() || cfg.CohereModel != env.Model() {
		t.Fatalf("パスが埋まっていない: %+v", cfg)
	}

	// 明示した Python / モデル、別の backend には触れない。
	for _, c := range []config.Config{
		func() config.Config { c := config.Default(); c.CoherePython = "/p"; return c }(),
		func() config.Config { c := config.Default(); c.CohereModel = "/m"; return c }(),
		func() config.Config { c := config.Default(); c.Backend = config.BackendWhisper; return c }(),
	} {
		before := c
		if _, managed, _ := UseManagedCohere(&c); managed || c.CoherePython != before.CoherePython || c.CohereModel != before.CohereModel {
			t.Fatalf("変えてはいけない設定を変えた: %+v", c)
		}
	}
}

func TestEnsureCohereWithoutTerminalAsksForSetup(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	cfg := config.Default()
	err := EnsureCohere(context.Background(), &cfg, strings.NewReader(""), &strings.Builder{}, false)
	if err == nil || !strings.Contains(err.Error(), "sokki setup") {
		t.Fatalf("sokki setup を案内するはず: %v", err)
	}
}

func TestEnsureCohereDeclined(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	cfg := config.Default()
	var out strings.Builder
	err := EnsureCohere(context.Background(), &cfg, strings.NewReader("n\n"), &out, true)
	if err == nil || !strings.Contains(err.Error(), "中止") {
		t.Fatalf("中止するはず: %v", err)
	}
	if !strings.Contains(out.String(), "[Y/n]") {
		t.Fatalf("確認していない: %q", out.String())
	}
}

// 入力が閉じている (EOF) ときは、確認に同意したとみなさない。
func TestEnsureCohereEOFIsNotConsent(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	cfg := config.Default()
	err := EnsureCohere(context.Background(), &cfg, strings.NewReader(""), &strings.Builder{}, true)
	if err == nil || !strings.Contains(err.Error(), "応答が無い") {
		t.Fatalf("EOF で中止するはず: %v", err)
	}
}
