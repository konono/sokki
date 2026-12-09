//go:build !windows

package app

import (
	"os"
	"os/signal"
	"syscall"
)

// resizeEvents は SIGWINCH を受けるたびに通知する。stop で通知を止めて ch を閉じる。
func resizeEvents() (ch <-chan os.Signal, stop func()) {
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGWINCH)
	return c, func() {
		signal.Stop(c)
		close(c)
	}
}
