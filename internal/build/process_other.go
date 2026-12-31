//go:build !darwin && !linux && !windows

package build

import (
	"os/exec"
	"time"
)

func isolateBuild(cmd *exec.Cmd) { cmd.WaitDelay = 2 * time.Second }
