//go:build windows

package disk

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWindowsACLRejectsEveryoneAndLockdownRestores(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "priv")
	if err := EnsurePrivateDir(dir); err != nil {
		t.Fatalf("EnsurePrivateDir failed on Windows: %v", err)
	}
	key := filepath.Join(dir, "publisher.key")
	if err := os.WriteFile(key, []byte("01234567890123456789012345678901"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := LockdownPrivateFile(key); err != nil {
		t.Fatalf("LockdownPrivateFile failed on Windows: %v", err)
	}

	// Grant Everyone read permission using icacls -> CheckPrivateFile MUST reject it!
	icacls := filepath.Join(os.Getenv("SystemRoot"), "System32", "icacls.exe")
	if out, err := exec.Command(icacls, key, "/grant", "*S-1-1-0:R").CombinedOutput(); err != nil {
		t.Fatalf("icacls grant Everyone failed: %v\n%s", err, out)
	}
	if err := CheckPrivateFile(key); err == nil {
		t.Fatal("CheckPrivateFile accepted file readable by Everyone (S-1-1-0)")
	}

	// Re-applying LockdownPrivateFile must strip Everyone and pass CheckPrivateFile again!
	if err := LockdownPrivateFile(key); err != nil {
		t.Fatalf("LockdownPrivateFile failed to restore owner-only ACL: %v", err)
	}

	// Grant Everyone read permission on directory -> EnsurePrivateDir MUST fail (not silently mask)!
	if out, err := exec.Command(icacls, dir, "/grant", "*S-1-1-0:(OI)(CI)R").CombinedOutput(); err != nil {
		t.Fatalf("icacls grant Everyone on dir failed: %v\n%s", err, out)
	}
	if err := CheckPrivateDir(dir); err == nil {
		t.Fatal("CheckPrivateDir accepted directory readable by Everyone")
	}
	if err := EnsurePrivateDir(dir); err == nil {
		t.Fatal("EnsurePrivateDir masked existing loose directory")
	}
}
