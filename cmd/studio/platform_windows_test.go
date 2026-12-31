//go:build windows

package main

import (
	"runtime"
	"testing"
)

func TestCreateModernFolderDialogCOM(t *testing.T) {
	doneCh := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		dlg, cleanup, err := createModernFolderDialog("Test Folder Picker")
		if err != nil {
			doneCh <- err
			return
		}
		if dlg == nil {
			cleanup()
			doneCh <- nil
			return
		}
		cleanup()
		doneCh <- nil
	}()
	if err := <-doneCh; err != nil {
		t.Fatalf("createModernFolderDialog COM setup failed on Windows: %v", err)
	}
}
