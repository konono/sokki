//go:build !windows

package ui

import (
	"syscall"
	"unsafe"
)

// TIOCGWINSZ (darwin) で端末の大きさを取得する。
const tiocgwinsz = 0x40087468

type winsize struct {
	Row, Col, Xpixel, Ypixel uint16
}

func termSizeOf(fd uintptr) (rows, cols int, ok bool) {
	var ws winsize
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL,
		fd, uintptr(tiocgwinsz), uintptr(unsafe.Pointer(&ws)))
	if errno == 0 && ws.Row > 0 && ws.Col > 0 {
		return int(ws.Row), int(ws.Col), true
	}
	return 0, 0, false
}

// isTerminal は端末サイズの問い合わせ (TIOCGWINSZ) が成功するかで判定する
// (/dev/null も文字デバイスだが、この問い合わせは ENOTTY で失敗する)。
// 大きさがまだ 0x0 の端末も端末とみなす。
func isTerminal(fd uintptr) bool {
	var ws winsize
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL,
		fd, uintptr(tiocgwinsz), uintptr(unsafe.Pointer(&ws)))
	return errno == 0
}

// enableVirtualTerminal は ANSI エスケープを使えるようにする (Unix の端末は常に使える)。
func enableVirtualTerminal(uintptr) bool { return true }
