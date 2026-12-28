package main

import (
	"archive/zip"
	"encoding/json"
	"os"
	"path/filepath"
	"project2app/internal/release"
	"project2app/internal/update"
	"testing"
)

func TestPublisherChannel(t *testing.T) {
	s := library(t)
	s.output = t.TempDir()
	ctx := t.Context()
	p := s.v.Book.current()
	add := func(id, version, name string) artifact {
		path := filepath.Join(s.output, name)
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		w := zip.NewWriter(f)
		z, e := w.Create("product.json")
		if e != nil {
			t.Fatal(e)
		}
		product := release.DefaultProduct()
		product.ID = id
		product.Version = version
		if e = json.NewEncoder(z).Encode(product); e != nil || w.Close() != nil || f.Close() != nil {
			t.Fatal("zip")
		}
		sum, e := release.HashContext(ctx, path)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(path+".sha256", []byte(sum+"  "+name+"\n"), 0600); e != nil {
			t.Fatal(e)
		}
		st, _ := os.Stat(path)
		item := artifact{Name: name, Digest: sum, Bytes: st.Size()}
		p.Exports = append(p.Exports, item)
		return item
	}
	a := add(p.ID, "1.1.0", "初版.exe")
	b := add(p.ID, "1.2.0", "新版.exe")
	c := add("p-0101010101010101", "2.0.0", "其他项目.exe")
	if s.dispatch(request{Action: "publishFeed", Project: p.ID, ID: a.Name, ConfirmedDigest: "changed"}) == nil {
		t.Fatal("wrong confirmation")
	}
	if s.publishExport(ctx, c.Name) == nil {
		t.Fatal("wrong project")
	}
	if e := s.publishExport(ctx, a.Name); e != nil {
		t.Fatal(e)
	}
	pub := s.v.Publication.Public
	key, feed := s.publisherPaths(p.ID)
	if _, e := update.CreatePublisherKey(key); e == nil {
		t.Fatal("overwrote private key")
	}
	if e := s.publishExport(ctx, b.Name); e != nil || pub != s.v.Publication.Public {
		t.Fatal(e)
	}
	if e := s.publishExport(ctx, b.Name); e != nil {
		t.Fatal("idempotent republish", e)
	}
	old, _ := os.ReadFile(feed)
	if s.publishExport(ctx, a.Name) == nil {
		t.Fatal("downgrade")
	}
	if err := os.Rename(key, key+".private"); err != nil {
		t.Fatal(err)
	}
	if s.publishExport(ctx, b.Name) == nil {
		t.Fatal("lost key")
	}
	if _, e := update.CreatePublisherKey(key); e != nil {
		t.Fatal(e)
	}
	if s.publishExport(ctx, b.Name) == nil {
		t.Fatal("different publisher")
	}
	after, _ := os.ReadFile(feed)
	if string(old) != string(after) {
		t.Fatal("overwrote valid manifest")
	}
	d, e := update.Fetch(ctx, update.Source{Feed: feed, Key: pub}, p.ID, "1.1.0", t.TempDir())
	if e != nil || d.Entry.File != b.Name {
		t.Fatal("client rejected published export", e)
	}
}
