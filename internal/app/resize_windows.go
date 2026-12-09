//go:build windows

package app

import (
	"os"
	"sync"
	"time"

	"github.com/konono/sokki/internal/ui"
)

// resizeEvents は Windows に SIGWINCH が無いので、コンソールの大きさを
// 定期的に確かめ、変わったときに通知する。stop で通知を止めて ch を閉じる。
func resizeEvents() (ch <-chan os.Signal, stop func()) {
	c := make(chan os.Signal, 1)
	done := make(chan struct{})
	var once sync.Once
	go func() {
		defer close(c)
		rows, cols := ui.TermSize()
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				if r, cl := ui.TermSize(); r != rows || cl != cols {
					rows, cols = r, cl
					select {
					case c <- os.Interrupt: // 値は使わない (変化の通知だけ)
					default:
					}
				}
			}
		}
	}()
	return c, func() { once.Do(func() { close(done) }) }
}
