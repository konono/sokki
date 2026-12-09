//go:build !windows

package board

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// REVIEW.md [P1] 履歴への書き込みが失敗しても、.md と控えを新版にしないこと。
//
// 履歴を「閉じた pipe への symlink」にすると、OpenFile は成功するが
// 書き込みが broken pipe で失敗する。追記方式ではこの時点で
// .md と控えが既に新版になっていた。
func TestPublishFailsCleanlyWhenHistoryWriteFails(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(filepath.Join(dir, "m.txt"))

	// 旧版を 1 つ作っておく。
	if _, err := s.Publish(Board{Topic: "旧の内容"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	oldMD, _ := os.ReadFile(s.MarkdownPath())
	oldState, _ := os.ReadFile(s.StatePath())

	// 履歴を、書き込みが失敗する対象への symlink に差し替える。
	if err := os.Remove(s.HistoryPath()); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "deadpipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("fifo を作れない: %v", err)
	}
	// 読み手を開いてすぐ閉じる → 以後の書き込みは broken pipe になる。
	rd, err := os.OpenFile(fifo, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Skipf("fifo を開けない: %v", err)
	}
	rd.Close()
	if err := os.Symlink(fifo, s.HistoryPath()); err != nil {
		t.Fatal(err)
	}

	_, perr := s.Publish(Board{Topic: "新しい内容"}, time.Now())
	if perr == nil {
		t.Fatal("履歴を書けないのに公開が成功した")
	}
	if s.Version() != 1 {
		t.Errorf("失敗したのに版が進んだ: %d", s.Version())
	}

	// .md と控えが新版になっていないこと。
	gotMD, _ := os.ReadFile(s.MarkdownPath())
	if string(gotMD) != string(oldMD) {
		t.Errorf("公開失敗なのに .md が変わった:\n%s", gotMD)
	}
	if strings.Contains(string(gotMD), "新しい内容") {
		t.Errorf(".md に新内容が残った:\n%s", gotMD)
	}
	gotState, _ := os.ReadFile(s.StatePath())
	if string(gotState) != string(oldState) {
		t.Errorf("公開失敗なのに控えが変わった:\n%s", gotState)
	}
}

// REVIEW.md [P1] 読み取り経路 (LoadState) も名前付きパイプで固まらないこと。
func TestLoadStateDoesNotHangOnFIFO(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(filepath.Join(dir, "m.txt"))

	fifo := filepath.Join(dir, "deadpipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("fifo を作れない: %v", err)
	}
	if err := os.Symlink(fifo, s.HistoryPath()); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- s.LoadState() }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("名前付きパイプの履歴がエラーにならない")
		}
		if !strings.Contains(err.Error(), "通常のファイルではありません") {
			t.Errorf("理由が分からない: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("LoadState が応答しない (名前付きパイプで停止)")
	}
}

// 控えが名前付きパイプでも固まらないこと。
func TestLoadStateDoesNotHangOnFIFOState(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(filepath.Join(dir, "m.txt"))

	fifo := filepath.Join(dir, "deadpipe2")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("fifo を作れない: %v", err)
	}
	if err := os.Symlink(fifo, s.StatePath()); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- s.LoadState() }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("名前付きパイプの控えがエラーにならない")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("LoadState が応答しない")
	}
}

// versionFromHistory も固まらないこと。
func TestVersionFromHistoryDoesNotHangOnFIFO(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "p")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("fifo を作れない: %v", err)
	}
	link := filepath.Join(dir, "h.md")
	if err := os.Symlink(fifo, link); err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() { done <- versionFromHistory(link) }()
	select {
	case got := <-done:
		if got != 0 {
			t.Errorf("版 = %d, want 0", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("versionFromHistory が応答しない")
	}
}
