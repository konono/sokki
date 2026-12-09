package app

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/konono/sokki/internal/config"
	"github.com/konono/sokki/internal/eval"
	"github.com/konono/sokki/internal/ui"
)

// TestCohereTranscribeFilesEndToEnd は `sokki transcribe` と同じ経路
// (ffmpeg でのファイル読込 → 区間検出 → Cohere → .txt / .srt の公開) を、
// モデル同梱の日本語の実音声で通す。2 回目は処理済みとして飛ばすことも確かめる。
// SOKKI_E2E_COHERE=1 のときだけ実行する (先に sokki setup が必要)。
func TestCohereTranscribeFilesEndToEnd(t *testing.T) {
	if os.Getenv("SOKKI_E2E_COHERE") != "1" {
		t.Skip("SOKKI_E2E_COHERE=1 のときだけ実行します (先に sokki setup が必要)")
	}
	cfg := config.Default()
	env, managed, err := UseManagedCohere(&cfg)
	if err != nil || !managed {
		t.Fatalf("既定の Cohere 環境を使えません: managed=%v err=%v", managed, err)
	}
	if err := env.Check(); err != nil {
		t.Fatalf("先に sokki setup を実行してください: %v", err)
	}
	ResolveFFmpeg(&cfg)
	items := japaneseSamples(t, env.Model())
	out := filepath.Join(t.TempDir(), "out")
	var inputs []string
	for _, it := range items {
		inputs = append(inputs, it.AudioPath)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	con := ui.NewWith(io.Discard, false)
	rep, err := TranscribeFiles(ctx, cfg, FileOptions{Inputs: inputs, OutDir: out}, con)
	if err != nil || rep.Done != len(items) {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	// 誤り率は録音経路の E2E と同じく、全発話をまとめて見る (短い発話 1 つだと数文字で上限を超える)。
	var errs, total int
	for _, it := range items {
		name := outputBase(it.AudioPath)
		lines, err := readTranscriptBodies(filepath.Join(out, name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		ref, hyp := eval.Normalize(it.Reference), eval.Normalize(strings.Join(lines, ""))
		e := eval.Align(ref, hyp).Total()
		errs, total = errs+e, total+len([]rune(ref))
		t.Logf("%s: 誤り %d / %d 文字 認識: %s", name, e, len([]rune(ref)), strings.Join(lines, " "))
		srt, err := os.ReadFile(filepath.Join(out, name+".srt"))
		if err != nil || !strings.HasPrefix(string(srt), "1\n00:00:") {
			t.Fatalf("%s.srt: %v\n%s", name, err, srt)
		}
	}
	cer := float64(errs) / float64(total)
	t.Logf("CER %.2f%%", 100*cer)
	if cer > cohereE2EMaxCER {
		t.Fatalf("CER %.2f%% が上限 %.0f%% を超えました", 100*cer, 100*cohereE2EMaxCER)
	}
	rep, err = TranscribeFiles(ctx, cfg, FileOptions{Inputs: inputs, OutDir: out}, con)
	if err != nil || rep.Skipped != len(items) {
		t.Fatalf("2 回目 rep=%+v err=%v", rep, err)
	}
}
