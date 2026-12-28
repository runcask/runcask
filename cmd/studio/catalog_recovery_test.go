package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRecoverCatalog(t *testing.T) {
	for _, missing := range []bool{true, false} {
		s := library(t)
		if e := s.dispatch(request{Action: "addTemplate", ID: "保留模板"}); e != nil {
			t.Fatal(e)
		}
		path := s.catalogPath()
		if missing {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(path, []byte("bad"), 0600); err != nil {
			t.Fatal(err)
		}
		if s.save(s.v.Book) == nil {
			t.Fatal("clobbered external change")
		}
		other := &studio{home: s.home, base: s.base, output: s.output}
		other.v.Mode = "builder"
		other.configError = other.loadCatalog()
		other.v.CatalogRecovery = other.offerCatalog()
		if other.configError == nil || other.v.CatalogRecovery == nil || other.v.CatalogRecovery.Templates != 1 {
			t.Fatal("no recovery")
		}
		id := other.v.CatalogRecovery.ID
		if other.do("recoverCatalog", "stale") == nil {
			t.Fatal("stale offer")
		}
		if e := other.do("recoverCatalog", id); e != nil {
			t.Fatal(e)
		}
		if other.configError != nil || other.v.Book.Templates[0].Name != "保留模板" || other.v.CatalogRecovery != nil {
			t.Fatal("incomplete")
		}
		matches, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "projects-damaged-*"))
		if !missing {
			if len(matches) != 1 {
				t.Fatal("lost original")
			}
			b, e := os.ReadFile(matches[0])
			if e != nil || string(b) != "bad" {
				t.Fatal("bad preservation")
			}
		}
		if e := os.WriteFile(s.replicaPath(), []byte("corrupt"), 0600); e != nil {
			t.Fatal(e)
		}
		if s.offerCatalog() != nil {
			t.Fatal("bad backup accepted")
		}
	}
}
