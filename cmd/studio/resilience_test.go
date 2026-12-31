package main

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"runcask/internal/detect"
	"runcask/internal/jvm"
	"runcask/internal/release"
	"testing"
)

func TestVerifyLocalExport(t *testing.T) {
	dir := t.TempDir()
	item := artifact{Name: "演示 包.exe", Bytes: 4}
	path := filepath.Join(dir, item.Name)
	write := func(p, v string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(path, "demo")
	var err error
	item.Digest, err = release.HashContext(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	sum := item.Digest + "  " + item.Name + "\n"
	check := func(valid bool) {
		t.Helper()
		err := checkExport(context.Background(), dir, item)
		if (err == nil) != valid {
			t.Fatalf("want valid=%v, got %v", valid, err)
		}
	}
	check(false)
	write(path+".sha256", sum)
	check(true)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !errors.Is(checkExport(ctx, dir, item), context.Canceled) {
		t.Fatal("ignored cancellation")
	}
	write(path+".sha256", sum+"wrong")
	check(false)
	write(path+".sha256", sum)
	write(path, "Demo")
	check(false)
	write(path, "demo")
	if err = os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if os.Symlink(path+".old", path) == nil {
		check(false)
	}
	item.Name = "../" + item.Name
	if _, err := (&profile{Exports: []artifact{item}}).exported(item.Name); err == nil {
		t.Fatal("path accepted")
	}
}
func TestCancelOnlyMatchingTask(t *testing.T) {
	s := library(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.v.Busy = true
	s.enableCancel(cancel)
	id := s.v.CancelID
	for _, v := range []string{"", "stale"} {
		if s.do("cancelTask", v) == nil || ctx.Err() != nil {
			t.Fatal("stale cancel")
		}
	}
	if s.do("cancelTask", id) != nil || ctx.Err() == nil || s.do("cancelTask", id) == nil {
		t.Fatal("cancel must be single use")
	}
}
func TestBuildSurvivesScanAndFailure(t *testing.T) {
	suite := os.Getenv("P2A_SUITE")
	if suite == "" {
		t.Skip("needs HTTP8 sample")
	}
	s := library(t)
	src := filepath.Join(t.TempDir(), "src")
	if err := os.CopyFS(src, os.DirFS(filepath.Join(suite, "http8"))); err != nil {
		t.Fatal(err)
	}
	if err := s.dispatch(request{Action: "add", Source: src, Title: "Sample", Version: "1.0", Choices: detect.Choices{Jar: "app.jar"}}); err != nil {
		t.Fatal(err)
	}
	run := func(action string) error { return s.produce(context.Background(), action, "offline") }
	if err := run("build"); err != nil {
		t.Fatal(err)
	}
	bundle := s.cfg.Bundle
	check := func(s *studio) {
		t.Helper()
		if bundle == "" || s.v.NeedsBuild || s.cfg.Bundle != bundle || s.v.Book.current().Build != filepath.Base(bundle) || !regular(filepath.Join(bundle, "app.jar")) {
			t.Fatal("lost previous build")
		}
	}
	if err := run("scan"); err != nil {
		t.Fatal(err)
	}
	check(s)
	if err := os.WriteFile(filepath.Join(src, "app.jar"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if run("build") == nil {
		t.Fatal("invalid app accepted")
	}
	check(s)
	reopened := &studio{home: s.home, base: s.base, output: s.output}
	if err := reopened.loadCatalog(); err != nil {
		t.Fatal(err)
	}
	check(reopened)
	files, err := os.ReadDir(s.output)
	if err != nil || len(files) != 2 {
		t.Fatalf("unexpected output %v %v", files, err)
	}
}

func TestAuditFailurePreservesActiveBuild(t *testing.T) {
	suite := os.Getenv("P2A_SUITE")
	if suite == "" {
		t.Skip("needs sample")
	}
	root := filepath.Join(t.TempDir(), "inputs")
	if e := os.CopyFS(root, os.DirFS(filepath.Join(suite, "http8"))); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(root, "web", "index.html")
	if e := os.MkdirAll(filepath.Dir(file), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(file, []byte("welcome"), 0600); e != nil {
		t.Fatal(e)
	}
	s := library(t)
	if e := s.dispatch(request{Action: "add", Source: root, Title: "Demo", Version: "1.0", Choices: detect.Choices{Jar: "app.jar", Frontend: "web"}}); e != nil {
		t.Fatal(e)
	}
	if e := s.produce(context.Background(), "build", "offline"); e != nil {
		t.Fatal(e)
	}
	prev := s.cfg.Bundle
	if e := os.WriteFile(filepath.Join(root, "web", "config.json"), []byte(`{"apiKey":"synthetic-fixture"}`), 0600); e != nil {
		t.Fatal(e)
	}
	e := s.produce(context.Background(), "build", "offline")
	if e == nil || s.v.Risk == nil || s.v.Risk.Blocked != 1 || s.cfg.Bundle != prev {
		t.Fatalf("unexpected risk or build %v", e)
	}
}

func TestMacExportIndependentOfWindowsAndSource(t *testing.T) {
	if jvm.FindPython() == "" {
		t.Skip("requires Python 3")
	}
	s := library(t)
	if e := os.Mkdir(filepath.Join(s.base, "bin"), 0700); e != nil {
		t.Fatal(e)
	}
	var hdr [32]byte
	binary.LittleEndian.PutUint32(hdr[:], 0xfeedfacf)
	binary.LittleEndian.PutUint32(hdr[4:], 0x0100000c)
	binary.LittleEndian.PutUint32(hdr[12:], 2)
	if e := os.WriteFile(filepath.Join(s.base, "bin", "studio-darwin-arm64"), hdr[:], 0700); e != nil {
		t.Fatal(e)
	}
	src := t.TempDir()
	file := filepath.Join(src, "server.py")
	if e := os.WriteFile(file, []byte("print('hello')\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := s.dispatch(request{Action: "add", Source: src, Title: "Mac Demo", Version: "1.0", Choices: detect.Choices{DB: "none"}}); e != nil {
		t.Fatal(e)
	}
	if e := s.produce(t.Context(), "build", "offline"); e != nil {
		t.Fatal(e)
	}
	for _, sourcePresent := range []bool{true, false} {
		if !sourcePresent {
			if e := os.Remove(file); e != nil {
				t.Fatal(e)
			}
			s.inspect()
		}
		if e := s.produce(t.Context(), "exportMacOS", ""); e != nil {
			t.Fatalf("Mac export requires unrelated components (source present %v): %v", sourcePresent, e)
		}
		if e := release.VerifyMacOSPackage(t.Context(), s.v.Last); e != nil {
			t.Fatal(e)
		}
		if e := s.produce(t.Context(), "export", ""); e == nil {
			t.Fatal("missing Windows resources not detected")
		}
	}
	if got := len(s.v.Book.current().Exports); got != 2 {
		t.Fatalf("expected two Mac exports, got %d", got)
	}
}
