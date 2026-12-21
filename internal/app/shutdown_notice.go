package app

import (
	"os"
	"sync"
	"time"
)

// 終了の合図 (Ctrl-C・AI からの停止) を受けた直後に出すメッセージ。
// 残りの区間の認識と最後の要約には数秒〜数十秒かかるため、
// 何も出さないと止まったように見え、Ctrl-C を連打されやすい。
const (
	shutdownNotice  = "終了しています。残りの音声を文字にして保存するので、そのままお待ちください。"
	shutdownWaiting = "保存中です。終わると自動で終了します (Ctrl-C を押し続ける必要はありません)。"
)

// shutdownReminderGap は、終了処理中の Ctrl-C に応える間隔。
// 最初の Ctrl-C も sigs に届くので、合図の直後に届いたものは数えない。
const shutdownReminderGap = time.Second

// announceShutdown は stopped が閉じたらすぐに shutdownNotice を出し、
// その後 done が閉じるまで、届いた Ctrl-C に shutdownWaiting で応える
// (gap より短い間隔のものはまとめる)。終了処理そのものは止めない。
func announceShutdown(stopped <-chan struct{}, sigs <-chan os.Signal, done <-chan struct{}, gap time.Duration, say func(string)) {
	announceShutdownWith(shutdownNotice, shutdownWaiting, stopped, sigs, done, gap, say)
}

// skipHook は終了処理中の Ctrl-C で中止できる処理 (完成版の書き直し) を登録する。
// 登録中に届いた Ctrl-C は、待機の案内の代わりに登録した処理を中止する。
// 中止できるのはその処理だけで、終了処理全体は止めない。
//
// 終了の合図になった最初の Ctrl-C も sigs に届き、処理が遅れると登録の後で
// 読まれることがある。そのため終了後に読んだ Ctrl-C を数え、登録時に指定した
// 件数 (終了の合図が Ctrl-C だったなら 1) を超えた分だけを中止に使う。
type skipHook struct {
	mu    sync.Mutex
	stop  func()
	msg   string
	after int
}

// set は中止の手段と、中止したときに出すメッセージを登録する。
// after は中止に使わない件数 (終了後に読んだ Ctrl-C の通し番号がこれ以下なら案内だけ)。
func (h *skipHook) set(stop func(), msg string, after int) {
	h.mu.Lock()
	h.stop, h.msg, h.after = stop, msg, after
	h.mu.Unlock()
}

func (h *skipHook) clear() { h.set(nil, "", 0) }

// fire は終了後 n 件目の Ctrl-C を受けて、登録中かつ n が after を超えていれば
// 処理を中止し、出すメッセージを返す。1 回の登録につき 1 回だけ働く。
func (h *skipHook) fire(n int) (string, bool) {
	if h == nil {
		return "", false
	}
	h.mu.Lock()
	stop, msg := h.stop, h.msg
	if stop == nil || n <= h.after {
		h.mu.Unlock()
		return "", false
	}
	h.stop, h.msg = nil, ""
	h.mu.Unlock()
	stop()
	return msg, true
}

func announceShutdownWith(notice, waiting string, stopped <-chan struct{}, sigs <-chan os.Signal, done <-chan struct{}, gap time.Duration, say func(string)) {
	announceShutdownSkippable(notice, waiting, stopped, sigs, done, gap, nil, say)
}

// announceShutdownSkippable は announceShutdownWith と同じ動作で、hook に処理が
// 登録されている間に届いた Ctrl-C はその処理を中止する。
func announceShutdownSkippable(notice, waiting string, stopped <-chan struct{}, sigs <-chan os.Signal, done <-chan struct{}, gap time.Duration, hook *skipHook, say func(string)) {
	select {
	case <-stopped:
	case <-done:
		return
	}
	// 両方が閉じていたら (終了処理が済んだ後に合図が来た = 正常終了時の後始末)、
	// select はどちらを選ぶか決まらないので、終了済みを優先して何も出さない。
	select {
	case <-done:
		return
	default:
	}
	say(notice)
	last := time.Now()
	n := 0 // 終了後に読んだ Ctrl-C の件数 (終了の合図の分を含む)
	for {
		select {
		case <-sigs:
			n++
			if msg, ok := hook.fire(n); ok {
				say(msg)
				last = time.Now()
				continue
			}
			if now := time.Now(); now.Sub(last) >= gap {
				say(waiting)
				last = now
			}
		case <-done:
			return
		}
	}
}
