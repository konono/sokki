//go:build windows

// Package proc は子プロセスを端末のシグナルから隔離して起動する。
//
// Windows ではコンソールの Ctrl-C (CTRL_C_EVENT) が同じコンソールの全プロセスに届く。
// 子は CREATE_NEW_PROCESS_GROUP で起動して Ctrl-C を受けないようにし、
// 停止は親が明示的に行う。
package proc

import (
	"context"
	"os/exec"
	"strconv"
	"syscall"
)

// Command は独自の process group で動く子プロセスを組み立てる。
func Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP,
	}
	return cmd
}

// Terminate は子プロセスを子孫ごと停止して終了を待つ。
func Terminate(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	KillGroup(cmd)
	_ = cmd.Process.Kill()
	_, _ = cmd.Process.Wait()
}

// KillGroup は子プロセスを子孫ごと強制終了する (taskkill /T)。停止済みでもよい。
func KillGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
	kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = kill.Run()
}
