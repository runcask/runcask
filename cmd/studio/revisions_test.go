package main

import (
	"context"
	"os"
	"path/filepath"
	"project2app/internal/detect"
	"project2app/internal/probe"
	"testing"
	"time"
)

func TestSwitchHistory(t *testing.T) {
	root := os.Getenv("P2A_SUITE")
	if root == "" {
		t.Skip("sample bundles required")
	}
	s := library(t)
	if err := s.dispatch(request{Action: "add", Source: filepath.Join(root, "http8"), Title: "History", Version: "1.0"}); err != nil {
		t.Fatal(err)
	}
	c := s.v.Book.copy()
	p := c.current()
	for _, folder := range []string{"http8", "mini-db", "quarkus21"} {
		p.Build = "build-" + p.ID + "-" + folder
		dest := filepath.Join(s.output, p.Build)
		if err := os.CopyFS(dest, os.DirFS(filepath.Join(root, folder))); err != nil {
			t.Fatal(err)
		}
		p.Choices = detect.Choices{Jar: "app.jar"}
		p.remember(dest)
	}
	p.Pending = false
	if err := s.save(c); err != nil {
		t.Fatal(err)
	}
	s.activate(c)
	ctx, stop := context.WithTimeout(context.Background(), 25*time.Second)
	defer stop()
	err := probe.Persistent(ctx, s.cfg, s.root, func(string) {}, func(string) { stop() })
	if err != nil {
		t.Fatal(err)
	}
	selectRev := func(name string) error { return s.dispatch(request{Action: "selectBuild", Project: p.ID, ID: name}) }
	if selectRev("build-C2C-forbidden") == nil || selectRev(p.Revisions[1].Name) == nil || s.v.Book.current().Build != p.Build {
		t.Fatal("foreign build or incompatible SQL accepted")
	}
	if e := selectRev(p.Revisions[2].Name); e != nil {
		t.Fatal(e)
	}
	if len(probe.Backups(s.root)) != 1 || s.v.Runtime.JVM() != 8 {
		t.Fatal("missing backup or wrong runtime")
	}
	if e := os.WriteFile(filepath.Join(s.output, p.Build, "app.jar"), []byte("broken fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	if selectRev(p.Build) == nil || s.v.Runtime.JVM() != 8 {
		t.Fatal("tampered build accepted")
	}
}
