//go:build darwin || linux

package build

import (
	"os"
	"os/exec"
	"syscall"
	"time"
)

// Only terminate the group created for this task. A shell may be waiting on npm or a JVM.
func isolateBuild(cmd *exec.Cmd) {
	if cmd.Cancel == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	cmd.Cancel = func() error {
		if cmd.Process == nil || cmd.Process.Pid <= 1 {
			return os.ErrProcessDone
		}
		e := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if e == syscall.ESRCH {
			return os.ErrProcessDone
		}
		return e
	}
}
