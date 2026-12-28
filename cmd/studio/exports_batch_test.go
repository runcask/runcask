package main

import (
	"context"
	"os"
	"path/filepath"
	"project2app/internal/release"
	"testing"
)

func TestBatchChecksAndRepair(t *testing.T) {
	s := library(t)
	s.output = t.TempDir()
	ctx := t.Context()
	p := s.v.Book.current()
	for _, name := range []string{"a.exe", "b.exe", "c.exe"} {
		path := filepath.Join(s.output, name)
		if e := os.WriteFile(path, []byte("good"), 0600); e != nil {
			t.Fatal(e)
		}
		sum, e := release.HashContext(ctx, path)
		if e != nil {
			t.Fatal(e)
		}
		p.Exports = append(p.Exports, artifact{Name: name, Digest: sum, Bytes: 4})
	}
	if e := s.checkOne(ctx, "a.exe", true); e != nil {
		t.Fatal(e)
	}
	if s.checkOne(ctx, "a.exe", true) == nil {
		t.Fatal("replaced existing sidecar")
	}
	broken := filepath.Join(s.output, "b.exe")
	if e := os.WriteFile(broken, []byte("evil"), 0600); e != nil {
		t.Fatal(e)
	}
	if s.checkOne(ctx, "b.exe", true) == nil {
		t.Fatal("signed changed file")
	}
	if _, e := os.Stat(broken + ".sha256"); !os.IsNotExist(e) {
		t.Fatal("created invalid sidecar")
	}
	if s.verifyAll(ctx) == nil || len(s.v.ExportChecks) != 3 || !s.v.ExportChecks["a.exe"].Valid || s.v.ExportChecks["b.exe"].MissingSide || !s.v.ExportChecks["c.exe"].MissingSide {
		t.Fatal("wrong report", s.v.ExportChecks)
	}
	c, stop := context.WithCancel(ctx)
	stop()
	if s.verifyAll(c) != context.Canceled {
		t.Fatal("cancel")
	}
}
