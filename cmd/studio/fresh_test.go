package main

import (
	"os"
	"testing"
)

func TestFirstImportHasNoSample(t *testing.T) {
	s := library(t)
	s.v.NeedsBuild = true
	if e := os.WriteFile(s.catalogPath(), []byte(`{"Active":"","Projects":[]}`), 0600); e != nil {
		t.Fatal(e)
	}
	if e := s.loadCatalog(); e != nil || !s.v.Welcome {
		t.Fatal(e)
	}
	if e := s.dispatch(request{Action: "add", Title: "独立项目", Source: t.TempDir(), Version: "1.0"}); e != nil {
		t.Fatal(e)
	}
	if e := s.loadCatalog(); e != nil || len(s.v.Book.Projects) != 1 || s.v.Book.find("C2C") != nil || s.v.Welcome {
		t.Fatal("phantom project", e)
	}
	if e := s.do("archive", s.v.Book.Active); e == nil {
		t.Fatal("lost current selection")
	}
}
