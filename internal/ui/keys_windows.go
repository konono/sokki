//go:build windows

package ui

import (
	"fmt"
	"os"
	"sync"
	"syscall"
	"unsafe"
)

var (
	procSetConsoleMode        = kernel32.NewProc("SetConsoleMode")
	procReadConsoleInputW     = kernel32.NewProc("ReadConsoleInputW")
	procGetNumberOfConsoleEvs = kernel32.NewProc("GetNumberOfConsoleInputEvents")
)

const (
	enableProcessedInput = 0x0001 // Ctrl-C をシグナルとして扱う (残す)
	enableLineInput      = 0x0002
	enableEchoInput      = 0x0004

	keyEvent = 0x0001

	vkTab   = 0x09
	vkPrior = 0x21 // PageUp
	vkNext  = 0x22 // PageDown
	vkEnd   = 0x23
	vkHome  = 0x24
	vkUp    = 0x26
	vkDown  = 0x28

	waitTimeout = 0x00000102
)

// keyEventRecord は KEY_EVENT_RECORD。
type keyEventRecord struct {
	KeyDown         int32
	RepeatCount     uint16
	VirtualKeyCode  uint16
	VirtualScanCode uint16
	UnicodeChar     uint16
	ControlKeyState uint32
}

// inputRecord は INPUT_RECORD (Event は共用体で、最大の KEY_EVENT_RECORD に合わせる)。
type inputRecord struct {
	EventType uint16
	_         uint16
	Event     keyEventRecord
}

// Keys はコンソールのキー入力を読み、コールバックを呼ぶ。
//
// エコーと行入力だけを切り、ENABLE_PROCESSED_INPUT は残して Ctrl-C を壊さない。
// Stop で必ず元の入力モードへ戻す。
type Keys struct {
	h     syscall.Handle
	saved uint32

	once sync.Once
	stop chan struct{}
	done chan struct{}
}

// StartKeys はキー入力の読み取りを始める。
// コンソールでない場合はエラーを返す (呼び出し側は読み取りなしで続行する)。
func StartKeys(f *os.File, fn func(Key)) (*Keys, error) {
	if f == nil || fn == nil {
		return nil, fmt.Errorf("キー入力の設定が不正です")
	}
	h := syscall.Handle(f.Fd())
	var saved uint32
	if r, _, err := procGetConsoleMode.Call(uintptr(h), uintptr(unsafe.Pointer(&saved))); r == 0 {
		return nil, fmt.Errorf("コンソールの入力モードを取得できません: %w", err)
	}
	raw := saved&^(enableLineInput|enableEchoInput) | enableProcessedInput
	if r, _, err := procSetConsoleMode.Call(uintptr(h), uintptr(raw)); r == 0 {
		return nil, fmt.Errorf("コンソールの入力モードを変更できません: %w", err)
	}
	k := &Keys{h: h, saved: saved, stop: make(chan struct{}), done: make(chan struct{})}
	go k.loop(fn)
	return k, nil
}

// Stop は読み取りを止め、入力モードを元に戻す。複数回呼んでも安全。
func (k *Keys) Stop() {
	if k == nil {
		return
	}
	k.once.Do(func() {
		close(k.stop)
		<-k.done
		_, _, _ = procSetConsoleMode.Call(uintptr(k.h), uintptr(k.saved))
	})
}

func (k *Keys) loop(fn func(Key)) {
	defer close(k.done)
	var recs [16]inputRecord
	for {
		select {
		case <-k.stop:
			return
		default:
		}
		// 0.1 秒で戻して停止要求を拾う。入力イベントがあれば ReadConsoleInput は待たない。
		ev, err := syscall.WaitForSingleObject(k.h, 100)
		if err != nil {
			return
		}
		if ev == waitTimeout {
			continue
		}
		var avail uint32
		if r, _, _ := procGetNumberOfConsoleEvs.Call(uintptr(k.h), uintptr(unsafe.Pointer(&avail))); r == 0 {
			return
		}
		if avail == 0 {
			continue
		}
		var n uint32
		if r, _, _ := procReadConsoleInputW.Call(uintptr(k.h), uintptr(unsafe.Pointer(&recs[0])),
			uintptr(len(recs)), uintptr(unsafe.Pointer(&n))); r == 0 {
			return
		}
		for _, rec := range recs[:n] {
			if rec.EventType != keyEvent || rec.Event.KeyDown == 0 {
				continue
			}
			key := consoleKey(rec.Event.VirtualKeyCode, rec.Event.UnicodeChar)
			if key == KeyNone {
				continue
			}
			for i := uint16(0); i < max(rec.Event.RepeatCount, 1); i++ {
				select {
				case <-k.stop:
					return
				default:
				}
				fn(key)
			}
		}
	}
}

// consoleKey は仮想キーコードと文字をキーへ変換する (割り当ての無いキーは KeyNone)。
func consoleKey(vk, ch uint16) Key {
	switch vk {
	case vkUp:
		return KeyUp
	case vkDown:
		return KeyDown
	case vkPrior:
		return KeyPageUp
	case vkNext:
		return KeyPageDown
	case vkHome:
		return KeyHome
	case vkEnd:
		return KeyEnd
	case vkTab:
		return KeyFocusNext
	}
	if ch > 0 && ch < 0x80 {
		return plainKey(byte(ch)) // j/k/g/G/Space、Ctrl+d (0x04) / Ctrl+u (0x15)
	}
	return KeyNone
}
