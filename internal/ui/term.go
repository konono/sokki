package ui

import (
	"os"
	"strconv"
)

// TermSize は端末の行数・桁数を返す。取得できない場合は 30, 100 を返す。
func TermSize() (rows, cols int) {
	if r, c, ok := TermSizeOf(os.Stdout.Fd()); ok {
		return r, c
	}
	return 30, TermWidth()
}

// TermSizeOf は指定した fd (Windows ではハンドル) の端末サイズを返す。
// 端末でない場合は ok=false。
func TermSizeOf(fd uintptr) (rows, cols int, ok bool) {
	return termSizeOf(fd)
}

// TermWidth は端末の桁数を返す。取得できない場合は 100 を返す。
func TermWidth() int {
	if _, c, ok := termSizeOf(os.Stdout.Fd()); ok {
		return c
	}
	if v, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && v > 0 {
		return v
	}
	return 100
}

// IsTerminal は fd (Windows ではハンドル) が端末かを返す。入力・出力のどちらにも使える。
// /dev/null や NUL はファイルの種類では端末と区別しにくいため、端末としての問い合わせが
// 成功するかで判定する。
func IsTerminal(fd uintptr) bool {
	return isTerminal(fd)
}
