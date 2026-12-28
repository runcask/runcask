//go:build !windows

package probe

import (
	"os"
	"os/exec"
)

func prepareCommand(*exec.Cmd)               {}
func prepareService(*exec.Cmd)               {}
func guardService(*exec.Cmd) (func(), error) { return func() {}, nil }
func interruptService(cmd *exec.Cmd) bool    { return cmd.Process.Signal(os.Interrupt) == nil }
func checkPGUser() error                     { return nil }
