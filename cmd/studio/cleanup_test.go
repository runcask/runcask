package main

import (
	"os"
	"path/filepath"
	"project2app/internal/detect"
	"project2app/internal/release"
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
	if e == nil || !strings.Contains(e.Error(), "废纸篓") {
		t.Fatal(e)
	}
	b, e := os.ReadFile(src)
	if e != nil || string(b) != "fixture" || len(s.v.Book.current().Exports) != 5 {
		t.Fatal("rollback", e)
	}
}
