//go:build darwin

package ui

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// Keys は TTY のキー入力を読み、コールバックを呼ぶ。
//
// エコーと行バッファだけを切り、SIGINT (ISIG) は残す。
// Ctrl-C は従来どおりシグナルとして届く。
// Stop で必ず元の入力モードへ戻す。
type Keys struct {
	f     *os.File
	saved syscall.Termios

	once sync.Once
	stop chan struct{}
	done chan struct{}
}

// StartKeys はキー入力の読み取りを始める。
//
// 端末でない場合はエラーを返す (呼び出し側は読み取りなしで続行する)。
func StartKeys(f *os.File, fn func(Key)) (*Keys, error) {
	if f == nil || fn == nil {
		return nil, fmt.Errorf("キー入力の設定が不正です")
	}
	saved, err := getTermios(f.Fd())
	if err != nil {
		return nil, fmt.Errorf("端末の入力モードを取得できません: %w", err)
	}

	raw := saved
	// エコーと行バッファのみ切る。ISIG は残して Ctrl-C を壊さない。
	raw.Lflag &^= syscall.ECHO | syscall.ICANON
	// 読み取りが止まり続けないよう 0.1 秒で戻す (停止要求を拾うため)。
	raw.Cc[syscall.VMIN] = 0
	raw.Cc[syscall.VTIME] = 1
	if err := setTermios(f.Fd(), raw); err != nil {
		return nil, fmt.Errorf("端末の入力モードを変更できません: %w", err)
	}

	k := &Keys{
		f:     f,
		saved: saved,
		stop:  make(chan struct{}),
		done:  make(chan struct{}),
	}
	go k.loop(fn)
	return k, nil
}

// Stop は読み取りを止め、入力モードを元に戻す。
//
// 複数回呼んでも安全 (起動失敗経路と通常終了の両方から呼ぶ)。
func (k *Keys) Stop() {
	if k == nil {
		return
	}
	k.once.Do(func() {
		close(k.stop)
		<-k.done
		// 読み取りを止めてから戻す (戻した後に読むと行バッファに戻る)。
		_ = setTermios(k.f.Fd(), k.saved)
	})
}

func (k *Keys) loop(fn func(Key)) {
	defer close(k.done)
	buf := make([]byte, 64)
	// pending は読み切れなかったエスケープ列の断片。
	//
	// 矢印キーは "\x1b[A" の 3 バイトだが、Read が "\x1b" と "[A" に
	// 分かれて返ることがある。断片を次の読み取りへ繰り越さないと
	// キーが消える。
	var pending []byte
	var pendingAt time.Time
	// 断片が古くなっていれば捨てる。
	expire := func() {
		if len(pending) > 0 && time.Since(pendingAt) > escapeTimeout {
			pending = nil
		}
	}
	for {
		select {
		case <-k.stop:
			return
		default:
		}
		n, err := k.f.Read(buf)
		if err != nil {
			// VMIN=0 / VTIME=1 では、入力が無いまま待ち時間が切れると
			// 0 バイト = EOF として返る。これは終了ではないので続ける
			// (ここで抜けると、少し放置しただけでキー操作が効かなくなる)。
			if errors.Is(err, io.EOF) {
				expire()
				continue
			}
			// それ以外のエラーは諦める (録音は続く)。
			return
		}
		if n == 0 {
			expire()
			continue
		}
		data := buf[:n]
		if len(pending) > 0 {
			data = append(pending, data...)
			pending = nil
		}
		keys, rest := decodeKeys(data)
		if len(rest) > 0 {
			pending = append([]byte(nil), rest...)
			pendingAt = time.Now()
		}
		for _, key := range keys {
			select {
			case <-k.stop:
				return
			default:
			}
			fn(key)
		}
	}
}

func getTermios(fd uintptr) (syscall.Termios, error) {
	var t syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL,
		fd, uintptr(syscall.TIOCGETA), uintptr(unsafe.Pointer(&t)))
	if errno != 0 {
		return t, errno
	}
	return t, nil
}

func setTermios(fd uintptr, t syscall.Termios) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL,
		fd, uintptr(syscall.TIOCSETA), uintptr(unsafe.Pointer(&t)))
	if errno != 0 {
		return errno
	}
	return nil
}
