package probe

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsRuntimeFiles(t *testing.T) {
	dir := os.Getenv("P2A_WINDOWS_DEPS")
	if dir == "" {
		t.Skip("offline assets not set")
	}
	var cfg Config
	if e := Unpack(dir, t.TempDir(), &cfg); e != nil {
		t.Fatal(e)
	}
	if !cfg.Garnet || cfg.Cache == "" {
		t.Fatal("missing cache")
	}
}
func TestRejectModifiedArchive(t *testing.T) {
	dir := t.TempDir()
	if e := os.WriteFile(filepath.Join(dir, win64[0].name), []byte("test"), 0600); e != nil {
		t.Fatal(e)
	}
	if Unpack(dir, t.TempDir(), &Config{}) == nil {
		t.Fatal("wrong digest")
	}
}
