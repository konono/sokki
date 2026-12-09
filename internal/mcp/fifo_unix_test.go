//go:build !windows

package mcp

import (
	"github.com/konono/sokki/internal/session"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fifoHistory は会議の履歴を「名前付きパイプへの symlink」にする。
func fifoHistory(t *testing.T, transcriptPath string) {
	t.Helper()
	dir := filepath.Dir(transcriptPath)
	base := strings.TrimSuffix(filepath.Base(transcriptPath), filepath.Ext(transcriptPath))
	fifo := filepath.Join(dir, "deadpipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("fifo を作れない: %v", err)
	}
	if err := os.Symlink(fifo, filepath.Join(dir, base+".history.md")); err != nil {
		t.Fatal(err)
	}
}

// 終了済み会議の publish_summary が、固まらずエラーを返すこと。
func TestPublishAfterStopDoesNotHangOnFIFOHistory(t *testing.T) {
	useStateDir(t)
	dir := t.TempDir()
	tx := filepath.Join(dir, "m.txt")
	if err := os.WriteFile(tx, []byte("[00:00:01] 発言\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fifoHistory(t, tx)

	r := &session.Record{ID: "fifo1", PID: 999999, State: session.StateStopped,
		StartedAt: time.Now(), TranscriptPath: tx, MuxSession: testMux}
	if err := session.Save(r); err != nil {
		t.Fatal(err)
	}

	type result struct {
		out any
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, err := call(t, New(&mockLauncher{}), "publish_summary",
			map[string]any{"id": "fifo1", "topic": "後から要約"})
		done <- result{out, err}
	}()

	select {
	case got := <-done:
		if got.err == nil {
			t.Fatalf("名前付きパイプの履歴なのに成功した: %+v", got.out)
		}
		if !strings.Contains(got.err.Error(), "通常のファイルではありません") {
			t.Errorf("理由が分からない: %v", got.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("publish_summary が応答しない (名前付きパイプで停止)")
	}
}

// 終了済み会議の read_context が、固まらず確定行を返すこと。
func TestReadContextAfterStopDoesNotHangOnFIFOHistory(t *testing.T) {
	useStateDir(t)
	dir := t.TempDir()
	tx := filepath.Join(dir, "m.txt")
	if err := os.WriteFile(tx, []byte("[00:00:01] 発言\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fifoHistory(t, tx)

	r := &session.Record{ID: "fifo2", PID: 999999, State: session.StateStopped,
		StartedAt: time.Now(), TranscriptPath: tx, MuxSession: testMux}
	if err := session.Save(r); err != nil {
		t.Fatal(err)
	}

	done := make(chan map[string]any, 1)
	go func() {
		out, err := call(t, New(&mockLauncher{}), "read_context", map[string]any{"id": "fifo2"})
		if err != nil {
			done <- map[string]any{"err": err.Error()}
			return
		}
		done <- out
	}()

	select {
	case out := <-done:
		if msg, failed := out["err"]; failed {
			t.Fatalf("read_context がエラーを返した: %v", msg)
		}
		// 確定行は読めること (会議ボードだけが読めない)。
		// call は JSON を往復するため、行は []any になる。
		lines, ok := out["lines"].([]any)
		if !ok {
			t.Fatalf("lines が配列でない: %T (%+v)", out["lines"], out["lines"])
		}
		if len(lines) != 1 {
			t.Fatalf("確定行が読めていない: %d 行 (%+v)", len(lines), lines)
		}
		first, ok := lines[0].(map[string]any)
		if !ok {
			t.Fatalf("行の形式が不正: %T", lines[0])
		}
		if first["at"] != "00:00:01" || first["text"] != "発言" {
			t.Errorf("行の内容が不正: %+v", first)
		}
		// 会議ボードだけが読めないことが示されること。
		if out["board_error"] == nil {
			t.Errorf("会議ボードの読み取り失敗が示されない: %+v", out)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("read_context が応答しない (名前付きパイプで停止)")
	}
}
