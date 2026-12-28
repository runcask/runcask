package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInvalidActions(t *testing.T) {
	s := new(studio)
	s.v.NeedsBuild = true
	for _, name := range []string{"export", "bad", "stop", "reset"} {
		if s.do(name, "") == nil {
			t.Fatal(name)
		}
	}
	s.v.Busy = true
	for _, name := range []string{"backup", "quit", "start", "restore", "build", "reset"} {
		if s.do(name, "RESET") == nil {
			t.Fatal(name)
		}
	}
}
func TestOpenDiagLogAction(t *testing.T) {
	t.Setenv("P2A_OPEN_BROWSER", "0")
	s := library(t)
	if s.do("openDiagLog", "") == nil {
		t.Fatal("expected error when no diagnostic log exists")
	}
	logPath := s.diagLogPath()
	if err := os.WriteFile(logPath, []byte("sample log\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.do("openDiagLog", ""); err != nil {
		t.Fatalf("expected openDiagLog to succeed: %v", err)
	}
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "other.txt")
	if err := os.WriteFile(target, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, logPath); err == nil {
		if s.do("openDiagLog", "") == nil {
			t.Fatal("openDiagLog followed symlink")
		}
	}
}
