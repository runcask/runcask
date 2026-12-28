package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanReadOnly(t *testing.T) {
	dir := t.TempDir()
	if run([]string{"scan", "-json", dir}) != 1 {
		t.Fatal("invalid source accepted")
	}
	if run([]string{"build", "-out", filepath.Join(dir, "unused"), dir}) != 1 {
		t.Fatal("invalid build accepted")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatal("scan/build mutated invalid source")
	}
}
func TestCLI(t *testing.T) {
	if run([]string{"version"}) != 0 || run([]string{"invalid"}) != 2 || run([]string{"scan"}) != 2 {
		t.Fatal("exit codes")
	}
}
