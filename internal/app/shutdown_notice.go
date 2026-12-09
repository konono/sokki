package app

import (
	"os"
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

// announceShutdownWith は announceShutdown と同じ動作で、表示する文言を指定する。
func announceShutdownWith(notice, waiting string, stopped <-chan struct{}, sigs <-chan os.Signal, done <-chan struct{}, gap time.Duration, say func(string)) {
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
	for {
		select {
		case <-sigs:
			if now := time.Now(); now.Sub(last) >= gap {
				say(waiting)
				last = now
			}
		case <-done:
			return
		}
	}
}
