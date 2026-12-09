//go:build !darwin && !windows

package ui

import (
	"fmt"
	"os"
)

// Keys は TTY のキー入力を読む (この環境では未対応)。
type Keys struct{}

// StartKeys はこの環境では常に失敗する。
// 呼び出し側はキー操作なしで録音を続ける。
func StartKeys(f *os.File, fn func(Key)) (*Keys, error) {
	return nil, fmt.Errorf("この環境ではキー入力に対応していません")
}

// Stop は何もしない。
func (k *Keys) Stop() {}
