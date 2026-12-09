package audio

import (
	"bufio"
	"errors"
	"os"
	"testing"
	"time"
)

func TestCaptureReadDetectsStalledPipe(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	c := &Capture{
		stdout: r, reader: bufio.NewReader(r),
		stderr: &lockedBuffer{}, device: Device{Name: "test"},
		readTimeout: 30 * time.Millisecond,
	}
	start := time.Now()
	_, err = c.Read(320)
	if !errors.Is(err, ErrStalled) {
		t.Fatalf("停止した入力のエラー = %v, want ErrStalled", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("停止検知が遅い: %v", elapsed)
	}
}

// Windows の匿名パイプのように読み取り期限を設定できない場合の見張り。
func TestCaptureWatchdogDetectsStalledPipe(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close() // 先に書き手を閉じ、残った読み取りを終わらせる
	c := &Capture{
		stdout: r, reader: bufio.NewReader(r),
		stderr: &lockedBuffer{}, device: Device{Name: "test"},
		readTimeout: 30 * time.Millisecond,
	}
	start := time.Now()
	if _, err := c.readWithWatchdog(320); !errors.Is(err, ErrStalled) {
		t.Fatalf("停止した入力のエラー = %v, want ErrStalled", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("停止検知が遅い: %v", elapsed)
	}
}

func TestCaptureWatchdogReturnsSamples(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	c := &Capture{
		stdout: r, reader: bufio.NewReader(r),
		stderr: &lockedBuffer{}, device: Device{Name: "test"},
		readTimeout: time.Second,
	}
	if _, err := w.Write([]byte{1, 0, 0xff, 0xff}); err != nil {
		t.Fatal(err)
	}
	got, err := c.readWithWatchdog(2)
	if err != nil || len(got) != 2 || got[0] != 1 || got[1] != -1 {
		t.Fatalf("got %v, %v", got, err)
	}
}
