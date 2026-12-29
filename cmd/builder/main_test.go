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

func TestDoctorMissingDeps(t *testing.T) {
	empty := t.TempDir()
	t.Setenv("P2A_RUNTIMES", filepath.Join(empty, "runtimes"))
	t.Setenv("P2A_PORTABLE", filepath.Join(empty, "portable"))
	if code := run([]string{"doctor", "-deps", filepath.Join(empty, "deps"), "-bin", filepath.Join(empty, "bin"), "-json"}); code != 1 {
		t.Fatalf("expected doctor exit code 1 when deps/bin are missing, got %d", code)
	}
}

func TestDoctorRejectsCorruptRuntimeArchive(t *testing.T) {
	dir := t.TempDir()
	deps := filepath.Join(dir, "deps")
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(deps, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	// Codex reproducer: 9-byte corrupted jre.zip and invalid stub exes must NOT pass doctor!
	if err := os.WriteFile(filepath.Join(deps, "jre.zip"), []byte("corrupted"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "studio.exe"), []byte("not-a-pe"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "setup-stub.exe"), []byte("not-a-pe"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("P2A_RUNTIMES", filepath.Join(dir, "runtimes"))
	t.Setenv("P2A_PORTABLE", filepath.Join(dir, "portable"))
	if code := run([]string{"doctor", "-deps", deps, "-bin", bin, "-json"}); code != 1 {
		t.Fatalf("doctor accepted corrupt 9-byte jre.zip / invalid PE exes, exit=%d", code)
	}
}
