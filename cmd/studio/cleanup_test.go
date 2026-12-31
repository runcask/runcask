package main

import (
	"os"
	"path/filepath"
	"runcask/internal/detect"
	"runcask/internal/release"
	"runtime"
	"strings"
	"testing"
)

func TestProjectOnlyApproval(t *testing.T) {
	c, e := portableChoices(t.TempDir(), detect.Choices{UILabels: "确认文字"})
	if e != nil || c.UILabels != "" {
		t.Fatal("template should not include project approvals")
	}
}
func TestMixedRetirement(t *testing.T) {
	s := library(t)
	if e := os.MkdirAll(s.output, 0700); e != nil {
		t.Fatal(e)
	}
	p := s.v.Book.current()
	name := "old.exe"
	src := filepath.Join(s.output, name)
	if e := os.WriteFile(src, []byte("fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	sum, e := release.HashContext(t.Context(), src)
	if e != nil {
		t.Fatal(e)
	}
	p.Exports = []artifact{{Name: "a.exe"}, {Name: "b.exe"}, {Name: "c.exe"}, {Name: "gone.exe"}, {Name: name, Digest: sum, Bytes: 7}}
	// There is deliberately no native trash helper in this isolated test.
	// The surviving file should reach staging, then be restored on failure.
	_, targets := buildRetireSnapshot(t.Context(), s.output, s.v.Book, s.v.Publication)
	e = s.retire(t.Context(), retireConfirm{Targets: targets})
	if runtime.GOOS == "windows" {
		// On Windows, native SHFileOperationW moves staged files to the Recycle Bin directly.
		if e != nil {
			t.Fatalf("Windows native Recycle Bin retire failed: %v", e)
		}
		if _, statErr := os.Stat(src); !os.IsNotExist(statErr) {
			t.Fatalf("expected old.exe moved to Recycle Bin, stat err=%v", statErr)
		}
		if len(s.v.Book.current().Exports) != 3 {
			t.Fatalf("expected 3 retained exports, got %d", len(s.v.Book.current().Exports))
		}
		return
	}
	if e == nil || !strings.Contains(e.Error(), "废纸篓") {
		t.Fatal(e)
	}
	b, e := os.ReadFile(src)
	if e != nil || string(b) != "fixture" || len(s.v.Book.current().Exports) != 5 {
		t.Fatal("rollback", e)
	}
}
