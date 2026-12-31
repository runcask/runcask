package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runcask/internal/release"
	"testing"
)

func writeFakeMacOSArchive(t *testing.T, path string, prod release.Product) string {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("Demo.app/Contents/Resources/product.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(w).Encode(prod); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	sum, err := release.HashContext(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	return sum
}

func TestFindOrphansDetectsMacOSArchives(t *testing.T) {
	out := t.TempDir()
	pid := "p-0123456789abcdef"
	prod := release.Product{ID: pid, Title: "Demo", Version: "2.0.1", Brand: release.Branding{Accent: "#10695c"}}

	goodName := "Demo-2.0.1-macOS.zip"
	goodPath := filepath.Join(out, goodName)
	goodSum := writeFakeMacOSArchive(t, goodPath, prod)
	if err := os.WriteFile(goodPath+".sha256", []byte(goodSum+"  "+goodName+"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	badName := "Demo-2.0.0-macOS.zip"
	badPath := filepath.Join(out, badName)
	_ = writeFakeMacOSArchive(t, badPath, prod)
	if err := os.WriteFile(badPath+".sha256", []byte("0000000000000000000000000000000000000000000000000000000000000000  "+badName+"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	otherName := "Other-1.0.0-macOS.zip"
	otherProd := prod
	otherProd.ID = "p-fedcba9876543210"
	_ = writeFakeMacOSArchive(t, filepath.Join(out, otherName), otherProd)

	book := catalog{
		Active: pid,
		Projects: []profile{
			{Product: prod},
		},
	}
	orphans := findOrphansContext(context.Background(), out, book, publicationStatus{})
	if len(orphans) != 2 {
		t.Fatalf("expected 2 macOS orphans for project %s, got %+v", pid, orphans)
	}
	byName := map[string]orphan{}
	for _, o := range orphans {
		byName[o.Name] = o
	}
	if byName[goodName].Checksum != "valid" {
		t.Fatalf("expected %s checksum=valid, got %+v", goodName, byName[goodName])
	}
	if byName[badName].Checksum != "mismatch" {
		t.Fatalf("expected %s checksum=mismatch, got %+v", badName, byName[badName])
	}
}

func TestRepairItemIncludesPolyglotRuntimesOnMacOS(t *testing.T) {
	if got := repairItemForOS("Python 3", false, "darwin"); got != "python" {
		t.Fatalf("expected python for Python 3 on darwin, got %q", got)
	}
	if got := repairItemForOS("Node.js", false, "darwin"); got != "node" {
		t.Fatalf("expected node for Node.js on darwin, got %q", got)
	}
}
