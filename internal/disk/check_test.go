package disk

import (
	"archive/zip"
	"path/filepath"
	"testing"
)

func TestSpace(t *testing.T) {
	if check("restore", 4, 3, true) == nil || check("restore", 4, 4, true) != nil || check("restore", 4, 0, false) != nil || check("restore", -1, 0, false) == nil {
		t.Fatal("invalid space gate")
	}
	dir := t.TempDir()
	a, ok := FreeBytes(dir)
	b, ok2 := FreeBytes(filepath.Join(dir, "nested", "missing"))
	if ok != ok2 || ok && (a < 0 || b < 0) {
		t.Fatal(a, b)
	}
	f := &zip.File{FileHeader: zip.FileHeader{Name: "debug.pdb", UncompressedSize64: ^uint64(0)}}
	if CheckArchive(dir, "inflate", []*zip.File{f}, nil) == nil || CheckArchive(dir, "inflate", []*zip.File{f}, func(string) bool { return true }) != nil {
		t.Fatal("overflow or skipped entry")
	}
}
