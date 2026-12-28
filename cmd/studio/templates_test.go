package main

import (
	"path/filepath"
	"project2app/internal/detect"
	"testing"
)

func TestTemplateExchange(t *testing.T) {
	s := library(t)
	original := s.v.Book.Active
	save := func(raw string) error {
		return s.dispatch(request{Action: "importTemplate", TemplateJSON: raw, Source: "/tmp", Online: true})
	}
	const prefix = `{"Format":"Project2App/template/1","Template":{"Name":"计数器",`
	for _, bad := range []string{`"Source":"/tmp"`, `"Online":true`, `"UpdateKey":"x"`, `"Choices":{"SQL":"../app.sql"}`, `"Choices":{"Backend":"/tmp/path"}`, `"Choices":{"JVM":"12"}`, `"Brand":{"Accent":"oops"}`, `"Full":true}}{}`} {
		if save(prefix+bad+"}}") == nil {
			t.Fatal("invalid template accepted", bad)
		}
	}
	good := prefix + `"Choices":{"Framework":"http","DB":"postgresql","SQL":"seeds/visits.sql"}}}`
	if e := save(good); e != nil {
		t.Fatal(e)
	}
	if save(good) == nil {
		t.Fatal("duplicate")
	}
	if e := s.loadCatalog(); e != nil {
		t.Fatal(e)
	}
	c := s.v.Book
	if len(c.Templates) != 1 || c.Active != original || c.current().Online || c.current().Choices.DB != "" || c.Templates[0].Choices.DB != "postgresql" {
		t.Fatal("import touched project")
	}
}
func TestTemplates(t *testing.T) {
	s := library(t)
	base := t.TempDir()
	in := request{Action: "addTemplate", Source: base, ID: "示例", Choices: detect.Choices{SQL: filepath.Join(base, "sql", "prepare.sql"), DB: "postgresql", JVM: "21"}, Online: true, Full: true}
	if err := s.dispatch(in); err != nil {
		t.Fatal(err)
	}
	if s.dispatch(in) == nil {
		t.Fatal("duplicate accepted")
	}
	if e := s.loadCatalog(); e != nil {
		t.Fatal(e)
	}
	a := s.v.Book.Templates[0]
	if a.Choices.SQL != "sql/prepare.sql" || !a.Full || s.v.Book.current().Full {
		t.Fatal(a)
	}
	in.Action = "replaceTemplate"
	in.Choices.SQL = "/outside.sql"
	if s.dispatch(in) == nil {
		t.Fatal("external path")
	}
	in.Choices.SQL = ""
	if s.dispatch(in) != nil {
		t.Fatal("replace")
	}
	in.Action = "deleteTemplate"
	if s.dispatch(in) != nil || len(s.v.Book.Templates) != 0 {
		t.Fatal("remove")
	}
	// Validate options and WebDir on direct addTemplate / replaceTemplate.
	for _, bad := range []detect.Choices{
		{Heap: "99999"},
		{Health: "http://evil"},
		{JVM: "12"},
		{WebDir: "../escape"},
		{WebDir: "."},
		{WebDir: ".hidden"},
	} {
		if s.dispatch(request{Action: "addTemplate", Source: base, ID: "坏模板", Choices: bad}) == nil {
			t.Fatalf("invalid template choices accepted: %+v", bad)
		}
	}
	if err := s.dispatch(request{Action: "addTemplate", Source: base, ID: "有效模板", Choices: detect.Choices{WebDir: "dist/browser/"}}); err != nil {
		t.Fatal(err)
	}
	if got := s.v.Book.Templates[0].Choices.WebDir; got != "dist/browser" {
		t.Fatalf("expected cleaned WebDir, got %q", got)
	}
	if s.dispatch(request{Action: "replaceTemplate", Source: base, ID: "有效模板", Choices: detect.Choices{Heap: "64"}}) == nil {
		t.Fatal("replaceTemplate accepted invalid Heap")
	}
}
