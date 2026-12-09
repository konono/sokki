package app

import (
	"os"
	"sync"
	"testing"
	"time"
)

type sayRecorder struct {
	mu   sync.Mutex
	msgs []string
}

func (r *sayRecorder) say(m string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.msgs = append(r.msgs, m)
}

func (r *sayRecorder) got() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.msgs...)
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("時間内に条件を満たしませんでした")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// 終了の合図を受けたら、終了処理の完了を待たずにすぐ知らせる。
func TestAnnounceShutdownSpeaksImmediately(t *testing.T) {
	stopped, done := make(chan struct{}), make(chan struct{})
	sigs := make(chan os.Signal, 8)
	r := &sayRecorder{}
	finished := make(chan struct{})
	go func() { announceShutdown(stopped, sigs, done, time.Hour, r.say); close(finished) }()

	time.Sleep(20 * time.Millisecond)
	if len(r.got()) != 0 {
		t.Fatalf("合図の前に表示した: %q", r.got())
	}
	close(stopped)
	waitFor(t, func() bool { return len(r.got()) == 1 })
	if r.got()[0] != shutdownNotice {
		t.Fatalf("最初の表示 = %q", r.got()[0])
	}
	close(done)
	<-finished
}

// 最初の Ctrl-C (合図と同時に届く) には二重に応えず、
// その後の連打には間隔を空けて「保存中」と応える。
func TestAnnounceShutdownAnswersRepeatedCtrlC(t *testing.T) {
	stopped, done := make(chan struct{}), make(chan struct{})
	sigs := make(chan os.Signal, 8)
	r := &sayRecorder{}
	gap := 100 * time.Millisecond
	finished := make(chan struct{})
	go func() { announceShutdown(stopped, sigs, done, gap, r.say); close(finished) }()

	close(stopped)
	sigs <- os.Interrupt // 合図になった Ctrl-C そのもの
	waitFor(t, func() bool { return len(r.got()) == 1 })
	time.Sleep(20 * time.Millisecond)
	if n := len(r.got()); n != 1 {
		t.Fatalf("最初の Ctrl-C に二重に応えた: %q", r.got())
	}

	time.Sleep(gap)
	sigs <- os.Interrupt
	sigs <- os.Interrupt // 間隔内の連打はまとめる
	waitFor(t, func() bool { return len(r.got()) == 2 })
	time.Sleep(20 * time.Millisecond)
	if got := r.got(); len(got) != 2 || got[1] != shutdownWaiting {
		t.Fatalf("連打への応答 = %q", got)
	}
	close(done)
	<-finished
}

// 合図が無いまま終わったときは何も出さない。
func TestAnnounceShutdownSilentWithoutStop(t *testing.T) {
	stopped, done := make(chan struct{}), make(chan struct{})
	r := &sayRecorder{}
	close(done)
	announceShutdown(stopped, make(chan os.Signal), done, time.Hour, r.say)
	if len(r.got()) != 0 {
		t.Fatalf("合図が無いのに表示した: %q", r.got())
	}
}

// 正常に終わった後で合図の側も閉じた (後始末で context を閉じた) ときは何も出さない。
func TestAnnounceShutdownSilentWhenBothClosed(t *testing.T) {
	for i := 0; i < 200; i++ {
		stopped, done := make(chan struct{}), make(chan struct{})
		close(done)
		close(stopped)
		r := &sayRecorder{}
		announceShutdown(stopped, make(chan os.Signal), done, time.Hour, r.say)
		if len(r.got()) != 0 {
			t.Fatalf("終了後に表示した: %q", r.got())
		}
	}
}
