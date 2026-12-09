//go:build !windows

package app

import (
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/konono/sokki/internal/ui"
)

// SIGWINCH を受けて Split.Resize が呼ばれること。
//
// 実機では pane を広げても会議ボードが元の位置に残っていた
// (起動時に一度だけ ui.TermSize を読んでいたため)。
func TestViewFollowsTerminalResize(t *testing.T) {
	buf := &syncBuffer{}
	split := ui.NewSplit(buf, 24, 60, false)
	v := &view{con: ui.NewWith(buf, true), split: split}

	v.Start()
	t.Cleanup(v.Stop)

	// SIGWINCH を自分へ送る (既定動作は無視なので安全)。
	if err := syscall.Kill(os.Getpid(), syscall.SIGWINCH); err != nil {
		t.Fatalf("SIGWINCH を送れない: %v", err)
	}

	// ハンドラが端末サイズを取り直して Resize を呼ぶまで待つ。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if buf.Len() > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if buf.Len() == 0 {
		t.Fatal("SIGWINCH で再描画されなかった")
	}
}

// Stop でシグナル監視を止めること (多重 Stop でも落ちない)。
func TestViewStopEndsResizeWatch(t *testing.T) {
	buf := &syncBuffer{}
	v := &view{con: ui.NewWith(buf, true), split: ui.NewSplit(buf, 24, 60, false)}
	v.Start()
	v.Stop()
	v.Stop() // 二重 Stop

	// 監視終了後に SIGWINCH を送っても落ちないこと。
	if err := syscall.Kill(os.Getpid(), syscall.SIGWINCH); err != nil {
		t.Fatalf("SIGWINCH を送れない: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
}
