package main

import (
	"os"
	"path/filepath"
	"project2app/internal/detect"
	"testing"
)

func library(t *testing.T) *studio {
	t.Helper()
	home := t.TempDir()
	if e := os.Mkdir(filepath.Join(home, "studio"), 0700); e != nil {
		t.Fatal(e)
	}
	s := &studio{base: home, home: home, output: filepath.Join(home, "exports")}
	s.v.Mode = "builder"
	s.v.Source = home
	if e := s.loadCatalog(); e != nil {
		t.Fatal(e)
	}
	return s
}
func TestProfilesRestoreAndArchive(t *testing.T) {
	s := library(t)
	if s.root != s.home {
		t.Fatal("original database directory changed")
	}
	if e := s.dispatch(request{Action: "add", Source: t.TempDir(), Title: "新项目 A", Version: "1.2.3", Online: true}); e != nil {
		t.Fatal(e)
	}
	id, root := s.v.Book.Active, s.root
	if root == s.home || s.cfg.Bundle != "" || !s.v.NeedsBuild {
		t.Fatal("inherited a different payload")
	}
	if s.dispatch(request{Project: "C2C", Action: "archive", ID: id}) == nil {
		t.Fatal("stale tab")
	}
	if e := os.MkdirAll(root, 0700); e != nil {
		t.Fatal(e)
	}
	keep := filepath.Join(root, "sentinel")
	if e := os.WriteFile(keep, []byte("keep"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := s.do("archive", id); e != nil {
		t.Fatal(e)
	}
	if s.v.Book.Active != "C2C" || s.root != s.home {
		t.Fatal("wrong fallback")
	}
	if e := s.do("unarchive", id); e != nil {
		t.Fatal(e)
	}
	reopened := &studio{home: s.home, base: s.base, output: s.output}
	if e := reopened.loadCatalog(); e != nil {
		t.Fatal(e)
	}
	if reopened.v.Book.Active != id || reopened.root != root || reopened.v.Title != "新项目 A" || !reopened.v.Book.current().Online || !regular(keep) {
		t.Fatal("lost profile")
	}
}
func TestInvalidEditDoesNotPersist(t *testing.T) {
	s := library(t)
	if e := s.save(s.v.Book); e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(s.catalogPath())
	if s.dispatch(request{Action: "save", Source: s.v.Source, Title: "../x", Version: "2.1"}) == nil {
		t.Fatal("accepted path")
	}
	after, _ := os.ReadFile(s.catalogPath())
	if string(after) != string(b) || s.v.Title == "../x" {
		t.Fatal("clobbered catalog")
	}
	if e := os.WriteFile(s.catalogPath(), []byte("broken"), 0600); e != nil {
		t.Fatal(e)
	}
	if s.loadCatalog() == nil {
		t.Fatal("ignored invalid data")
	}
	after, _ = os.ReadFile(s.catalogPath())
	if string(after) != "broken" {
		t.Fatal("overwrote unknown version")
	}
}
func TestRetainOnlyMatchingBuild(t *testing.T) {
	s := library(t)
	c := s.v.Book.copy()
	p := c.current()
	p.Build = "build-C2C-abc"
	dest := filepath.Join(s.output, p.Build)
	if e := os.MkdirAll(dest, 0700); e != nil {
		t.Fatal(e)
	}
	writeLaunchFixture(t, dest)
	if e := s.save(c); e != nil {
		t.Fatal(e)
	}
	if e := s.loadCatalog(); e != nil || s.cfg.Bundle != dest || s.v.NeedsBuild {
		t.Fatal("lost build", e)
	}
	if e := s.dispatch(request{Action: "save", Source: t.TempDir(), Title: "新版本", Version: "1.1"}); e != nil {
		t.Fatal(e)
	}
	if s.cfg.Bundle != "" || !s.v.NeedsBuild || s.do("export", "") == nil {
		t.Fatal("exported stale build")
	}
}

func writeLaunchFixture(t *testing.T, dest string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dest, "manifest.json"), []byte(`{"Project":{"Version":"`+detect.Version+`"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "app.jar"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestMissingDemoKeepsSelectedBuild(t *testing.T) {
	s := library(t)
	c := s.v.Book.copy()
	c.current().Build = "build-C2C-working"
	dest := filepath.Join(s.output, c.current().Build)
	if err := os.MkdirAll(dest, 0700); err != nil {
		t.Fatal(err)
	}
	writeLaunchFixture(t, dest)
	s.activate(c)
	if s.do("defaults", "") == nil || s.cfg.Bundle != dest {
		t.Fatal("unavailable demo replaced the selected build")
	}
}

func TestRefreshDetectsMissingBuild(t *testing.T) {
	for _, name := range []string{"manifest.json", "app.jar", "invalid"} {
		t.Run(name, func(t *testing.T) {
			s := library(t)
			c := s.v.Book.copy()
			c.current().Build = "build-C2C-existing"
			dest := filepath.Join(s.output, c.current().Build)
			if err := os.MkdirAll(dest, 0700); err != nil {
				t.Fatal(err)
			}
			writeLaunchFixture(t, dest)
			s.activate(c)
			if s.v.NeedsBuild || s.v.Payload == "" {
				t.Fatal("fixture unavailable")
			}
			if name == "invalid" {
				if err := os.WriteFile(filepath.Join(dest, "manifest.json"), []byte("{}"), 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Remove(filepath.Join(dest, name)); err != nil {
				t.Fatal(err)
			}
			if err := s.do("refresh", ""); err != nil {
				t.Fatal(err)
			}
			if !s.v.NeedsBuild || s.v.Payload != "" || s.v.Runtime != nil || s.cfg.Bundle != "" {
				t.Fatal("still offering a missing build")
			}
			if s.do("start", "") == nil {
				t.Fatal("started a missing build")
			}
			writeLaunchFixture(t, dest)
			if err := s.do("refresh", ""); err != nil || s.v.NeedsBuild || s.v.Payload != dest {
				t.Fatal("did not recover", err)
			}
		})
	}
}
