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

// 完成版の書き直しを登録している間の Ctrl-C は、待機の案内の代わりに書き直しだけを中止する。
// 登録の前後の Ctrl-C は従来どおり案内だけ (終了処理は止めない)。
func TestAnnounceShutdownSkipsRegisteredStep(t *testing.T) {
	stopped, done := make(chan struct{}), make(chan struct{})
	sigs := make(chan os.Signal, 8)
	r := &sayRecorder{}
	hook := &skipHook{}
	finished := make(chan struct{})
	go func() {
		announceShutdownSkippable(shutdownNotice, shutdownWaiting, stopped, sigs, done, 0, hook, r.say)
		close(finished)
	}()
	close(stopped)
	waitFor(t, func() bool { return len(r.got()) == 1 })

	sigs <- os.Interrupt // 登録前: 案内だけ
	waitFor(t, func() bool { return len(r.got()) == 2 })
	if r.got()[1] != shutdownWaiting {
		t.Fatalf("登録前の Ctrl-C = %q", r.got()[1])
	}

	var mu sync.Mutex
	canceled := 0
	hook.set(func() { mu.Lock(); canceled++; mu.Unlock() }, "中止しました", 1)
	sigs <- os.Interrupt
	waitFor(t, func() bool { return len(r.got()) == 3 })
	if r.got()[2] != "中止しました" {
		t.Fatalf("登録中の Ctrl-C = %q", r.got()[2])
	}
	// 1 回の登録で中止は 1 回だけ。次の Ctrl-C は案内に戻る。
	sigs <- os.Interrupt
	waitFor(t, func() bool { return len(r.got()) == 4 })
	mu.Lock()
	n := canceled
	mu.Unlock()
	if n != 1 || r.got()[3] != shutdownWaiting {
		t.Fatalf("中止 %d 回、次の表示 %q", n, r.got()[3])
	}
	hook.clear()
	close(done)
	<-finished
}

func TestSkipHookNil(t *testing.T) {
	var h *skipHook
	if _, ok := h.fire(5); ok {
		t.Fatal("nil の hook が働いた")
	}
	h = &skipHook{}
	if _, ok := h.fire(5); ok {
		t.Fatal("未登録の hook が働いた")
	}
}

// 終了の合図になった最初の Ctrl-C が、書き直しの登録より後に読まれても中止しない
// (rev P1: 2 回目を押していないのに canceled になる競合)。
func TestSkipIgnoresDelayedInitialSignal(t *testing.T) {
	stopped, done := make(chan struct{}), make(chan struct{})
	sigs := make(chan os.Signal, 8)
	r := &sayRecorder{}
	hook := &skipHook{}
	var mu sync.Mutex
	canceled := 0
	// 最初の Ctrl-C を読む前に書き直しを登録する (終了の合図は Ctrl-C なので after=1)。
	hook.set(func() { mu.Lock(); canceled++; mu.Unlock() }, "中止しました", 1)
	sigs <- os.Interrupt // 終了の合図の Ctrl-C (まだ読まれていない)
	finished := make(chan struct{})
	go func() {
		announceShutdownSkippable(shutdownNotice, shutdownWaiting, stopped, sigs, done, 0, hook, r.say)
		close(finished)
	}()
	close(stopped)
	waitFor(t, func() bool { return len(r.got()) == 2 }) // 終了の案内 + 最初の Ctrl-C への案内
	mu.Lock()
	n := canceled
	mu.Unlock()
	if n != 0 || r.got()[1] != shutdownWaiting {
		t.Fatalf("最初の Ctrl-C で中止した: canceled=%d msgs=%q", n, r.got())
	}
	sigs <- os.Interrupt // 利用者がもう一度押した
	waitFor(t, func() bool { return len(r.got()) == 3 })
	mu.Lock()
	n = canceled
	mu.Unlock()
	if n != 1 || r.got()[2] != "中止しました" {
		t.Fatalf("2 回目で中止しない: canceled=%d msgs=%q", n, r.got())
	}
	close(done)
	<-finished
}

// 終了の合図が Ctrl-C でない (AI からの停止など、after=0) なら、最初の Ctrl-C で中止する。
func TestSkipFirstSignalWhenStoppedWithoutCtrlC(t *testing.T) {
	h := &skipHook{}
	called := false
	h.set(func() { called = true }, "中止", 0)
	if _, ok := h.fire(1); !ok || !called {
		t.Fatal("Ctrl-C 以外で止めた後の最初の Ctrl-C で中止しない")
	}
	h.set(func() {}, "中止", 1)
	if _, ok := h.fire(1); ok {
		t.Fatal("終了の合図の Ctrl-C で中止した")
	}
}
