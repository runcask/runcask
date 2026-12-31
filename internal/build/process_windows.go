//go:build windows

package build

import (
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

func isolateBuild(cmd *exec.Cmd) {
	const noWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: noWindow}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		// Terminate the entire build process tree (cmd.exe -> java.exe / node.exe) on cancel.
		kill := exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(cmd.Process.Pid))
		kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: noWindow}
		if err := kill.Run(); err == nil {
			return nil
		}
		return cmd.Process.Kill()
	}
	cmd.WaitDelay = 3 * time.Second
}
