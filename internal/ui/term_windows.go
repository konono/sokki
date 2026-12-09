//go:build windows

package ui

import (
	"syscall"
	"unsafe"
)

var (
	kernel32                       = syscall.NewLazyDLL("kernel32.dll")
	procGetConsoleMode             = kernel32.NewProc("GetConsoleMode")
	procGetConsoleScreenBufferInfo = kernel32.NewProc("GetConsoleScreenBufferInfo")
	procSetConsoleMode             = kernel32.NewProc("SetConsoleMode")
)

// enableVirtualTerminalProcessing はコンソール出力で ANSI エスケープを解釈させるフラグ。
const enableVirtualTerminalProcessing = 0x0004

type coord struct{ X, Y int16 }

type smallRect struct{ Left, Top, Right, Bottom int16 }

type consoleScreenBufferInfo struct {
	Size              coord
	CursorPosition    coord
	Attributes        uint16
	Window            smallRect
	MaximumWindowSize coord
}

// termSizeOf はコンソールの表示範囲 (バッファ全体ではなくウィンドウ) の大きさを返す。
// コンソールでない (ファイル・パイプ・NUL) 場合は失敗するので ok=false。
func termSizeOf(fd uintptr) (rows, cols int, ok bool) {
	var info consoleScreenBufferInfo
	r, _, _ := procGetConsoleScreenBufferInfo.Call(fd, uintptr(unsafe.Pointer(&info)))
	if r == 0 {
		return 0, 0, false
	}
	rows = int(info.Window.Bottom-info.Window.Top) + 1
	cols = int(info.Window.Right-info.Window.Left) + 1
	if rows <= 0 || cols <= 0 {
		return 0, 0, false
	}
	return rows, cols, true
}

// isTerminal は GetConsoleMode が成功するかで判定する。入力 (コンソール入力バッファ) と
// 出力 (スクリーンバッファ) のどちらでも成功し、リダイレクト先のファイル・パイプ・NUL では失敗する。
// (GetConsoleScreenBufferInfo は出力ハンドルにしか使えないので判定には使わない。)
func isTerminal(fd uintptr) bool {
	var mode uint32
	r, _, _ := procGetConsoleMode.Call(fd, uintptr(unsafe.Pointer(&mode)))
	return r != 0
}

// enableVirtualTerminal はコンソール出力で ANSI エスケープ (色・カーソル移動) を解釈させる。
// Windows Terminal は既定で有効、古いコンソール (conhost) でも Windows 10 以降は設定で有効にできる。
// 設定できなければ false (呼び出し側はエスケープを使わない表示にする)。
func enableVirtualTerminal(fd uintptr) bool {
	var mode uint32
	if r, _, _ := procGetConsoleMode.Call(fd, uintptr(unsafe.Pointer(&mode))); r == 0 {
		return false
	}
	if mode&enableVirtualTerminalProcessing != 0 {
		return true
	}
	r, _, _ := procSetConsoleMode.Call(fd, uintptr(mode|enableVirtualTerminalProcessing))
	return r != 0
}
