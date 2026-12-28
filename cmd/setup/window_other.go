//go:build !windows

package main

import "os/exec"

func separateWindow(*exec.Cmd)                      {}
func shortcut(string, string, bool) error           { return nil }
func nativeWelcome([]byte, string, string, int) int { return 0 }
func dialog(string, string, int) int                { return 0 }
func working(_, _, _ string, f func() error) error  { return f() }
