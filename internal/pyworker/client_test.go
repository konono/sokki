package pyworker

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func startEcho(t *testing.T, mode string) (*Client, error) {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not found")
	}
	source, err := os.ReadFile("testdata/echo_worker.py")
	if err != nil {
		t.Fatal(err)
	}
	return Start(context.Background(), Options{
		Name: "Echo", Python: python, Source: source, Args: []string{mode},
		ReadyTimeout: 10 * time.Second, RequestTimeout: 10 * time.Second,
	})
}

func TestTranscribeSequence(t *testing.T) {
	c, err := startEcho(t, "error_on_2")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	if got, err := c.Transcribe(ctx, make([]int16, 320), 16000); err != nil || got != "samples=320" {
		t.Fatalf("first = %q, %v", got, err)
	}
	// worker 側の推論失敗はエラーになるが、続く要求は処理できる。
	if _, err := c.Transcribe(ctx, make([]int16, 10), 16000); err == nil || !strings.Contains(err.Error(), "Echo 推論に失敗") {
		t.Fatalf("second should fail with worker error: %v", err)
	}
	if got, err := c.Transcribe(ctx, make([]int16, 5), 16000); err != nil || got != "samples=5" {
		t.Fatalf("third = %q, %v", got, err)
	}
	if _, err := c.Transcribe(ctx, make([]int16, 5), 8000); err == nil {
		t.Fatal("non-16k input must be rejected")
	}
	_ = c.Close()
	if _, err := c.Transcribe(ctx, make([]int16, 5), 16000); err == nil {
		t.Fatal("transcribe after close must fail")
	}
}

func TestStartupError(t *testing.T) {
	c, err := startEcho(t, "startup_error")
	if err == nil {
		c.Close()
		t.Fatal("startup_error must fail Start")
	}
	if !strings.Contains(err.Error(), "Echo worker の準備に失敗") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestStartRejectsZeroTimeouts(t *testing.T) {
	if _, err := Start(context.Background(), Options{Name: "x", Python: "/bin/false"}); err == nil {
		t.Fatal("zero timeouts must be rejected")
	}
}
