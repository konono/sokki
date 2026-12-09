//go:build !windows

package whisper

import (
	"context"
	"os"
	"syscall"
	"testing"
)

// REVIEW.md [P1] (実機確認) の回帰テスト。
//
// 実際の whisper-server が親と別の process group で起動していること。
// 端末の Ctrl-C は SIGINT を foreground process group 全体へ送るため、
// 同じ group に居ると終了間際の推論が
// "connection refused" で失敗する (実機で観測された症状)。
func TestIntegrationServerRunsInOwnProcessGroup(t *testing.T) {
	requireE2E(t)
	model := modelPath(t)

	c, err := Start(context.Background(), Options{
		ServerBin: "whisper-server", ModelPath: model, Language: "ja", Threads: 8,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()

	if c.cmd == nil || c.cmd.Process == nil {
		t.Fatal("サーバープロセスが取得できない")
	}
	parentPgid, err := syscall.Getpgid(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	serverPgid, err := syscall.Getpgid(c.cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	if serverPgid == parentPgid {
		t.Fatalf("whisper-server が親と同じ process group (pgid=%d) にいる "+
			"= 端末の Ctrl-C で直接 kill される", serverPgid)
	}
	t.Logf("親 pgid=%d / whisper-server pgid=%d (分離 OK)", parentPgid, serverPgid)

	// 分離されていれば Close まで推論できる。
	if _, err := c.Transcribe(context.Background(), make([]int16, 16000), 16000); err != nil {
		t.Fatalf("推論できない: %v", err)
	}
}
