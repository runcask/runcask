package main

import (
	"os"
	"path/filepath"
	"project2app/internal/detect"
	"testing"
)

func TestAdapterProfile(t *testing.T) {
	s := library(t)
	root := t.TempDir()
	if e := os.WriteFile(filepath.Join(root, "pom.xml"), []byte("<project/>"), 0600); e != nil {
		t.Fatal(e)
	}
	in := request{Action: "add", Title: "Demo", Source: root, Version: "1.0", Choices: detect.Choices{Entry: "/hello"}}
	if e := s.dispatch(in); e != nil {
		t.Fatal(e)
	}
	if !s.v.Scanned.Ready() || s.v.Scanned.Adapt.Entry != "/hello" {
		t.Fatal(s.v.Scanned)
	}
	for _, c := range s.v.Checks {
		switch c.Label {
		case "node", "npm", "mysql.zip", "dotnet.zip", "Redis":
			t.Fatal(c)
		}
	}
	in.Action = "save"
	in.Full = true
	in.Choices.DB = "mysql"
	in.Choices.Database = "demo"
	if e := s.dispatch(in); e != nil {
		t.Fatal(e)
	}
	if e := s.loadCatalog(); e != nil || !s.v.Book.current().Full || s.v.Scanned.Database != "demo" || !s.v.NeedsBuild {
		t.Fatal(e)
	}
}
