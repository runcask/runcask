//go:build !windows

package main

func startTray(string, string, func(), func() bool) func() { return func() {} }
