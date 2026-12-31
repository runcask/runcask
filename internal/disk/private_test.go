package disk

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestEnsureAndCheckPrivateDirAndFile(t *testing.T) {
	base := t.TempDir()
	privDir := filepath.Join(base, "keys")
	if err := EnsurePrivateDir(privDir); err != nil {
		t.Fatalf("EnsurePrivateDir failed: %v", err)
	}
	if err := CheckPrivateDir(privDir); err != nil {
		t.Fatalf("CheckPrivateDir failed on fresh private dir: %v", err)
	}

	privFile := filepath.Join(privDir, "publisher.key")
	if err := os.WriteFile(privFile, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := LockdownPrivateFile(privFile); err != nil {
		t.Fatalf("LockdownPrivateFile failed: %v", err)
	}
	if err := CheckPrivateFile(privFile); err != nil {
		t.Fatalf("CheckPrivateFile failed: %v", err)
	}

	if runtime.GOOS != "windows" {
		// Loose permissions must be rejected on Unix, and EnsurePrivateDir must not mask an existing loose dir.
		looseDir := filepath.Join(base, "loose-dir")
		if err := os.Mkdir(looseDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(looseDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := CheckPrivateDir(looseDir); err == nil {
			t.Fatal("CheckPrivateDir accepted 0755 directory")
		}
		if err := EnsurePrivateDir(looseDir); err == nil {
			t.Fatal("EnsurePrivateDir masked existing 0755 directory")
		}
		if err := os.Chmod(privFile, 0644); err != nil {
			t.Fatal(err)
		}
		if err := CheckPrivateFile(privFile); err == nil {
			t.Fatal("CheckPrivateFile accepted 0644 file")
		}
		// Symlinks must be rejected.
		link := filepath.Join(privDir, "link.key")
		if err := os.Symlink(privFile, link); err != nil {
			t.Fatal(err)
		}
		if err := CheckPrivateFile(link); err == nil {
			t.Fatal("CheckPrivateFile accepted symlink")
		}
	}
}
