package release

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"runcask/internal/build"
	"runcask/internal/detect"
	"runcask/internal/jvm"
	"strings"
	"testing"
)

func TestPolyglotExportSkipsJREOnBothTargets(t *testing.T) {
	if jvm.FindPython() == "" {
		t.Skip("python3 not installed")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	exampleDir := filepath.Join(repoRoot, "examples", "python-http")
	tmp := t.TempDir()
	bundle := filepath.Join(tmp, "py-bundle")
	if _, err := build.Run(context.Background(), exampleDir, bundle, build.Options{
		Choices: detect.Choices{DB: "sqlite", SQL: "seeds/visits.sql"},
		Offline: true,
	}); err != nil {
		t.Fatalf("build.Run failed: %v", err)
	}

	binDir := filepath.Join(tmp, "bin")
	depsDir := filepath.Join(tmp, "empty-deps")
	if err := os.MkdirAll(binDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(depsDir, 0700); err != nil {
		t.Fatal(err)
	}
	// Stage minimal PE stubs and Mach-O stub — deliberately NO jre.zip in depsDir!
	if err := os.WriteFile(filepath.Join(binDir, "setup-stub.exe"), minimalAMD64PE(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "studio.exe"), minimalAMD64PE(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "studio"), minimalMachO64(), 0755); err != nil {
		t.Fatal(err)
	}

	prod := Product{
		ID:      "p-0123456789abcdef",
		Title:   "PyCounter",
		Version: "2.0.0",
		Brand:   Branding{Accent: "#10695c"},
	}

	// 1. Windows .exe export succeeds with EMPTY depsDir (no JRE required!)
	winOut := filepath.Join(tmp, "PyCounter-Setup.exe")
	if err := PublishWithSigning(context.Background(), binDir, bundle, depsDir, winOut, prod, "", false, false, nil); err != nil {
		t.Fatalf("PublishWithSigning for Python+SQLite without JRE failed: %v", err)
	}
	zr, err := zip.OpenReader(winOut)
	if err != nil {
		t.Fatal(err)
	}
	hasPyApp := false
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "deps/jre") {
			t.Fatalf("unexpected JRE embedded in Python Windows installer: %s", f.Name)
		}
		if f.Name == "app/python-app/server.py" {
			hasPyApp = true
		}
	}
	zr.Close()
	if !hasPyApp {
		t.Fatal("missing app/python-app/server.py in Windows installer")
	}

	// 2. macOS .app.zip export succeeds with zero JRE
	macOut := filepath.Join(tmp, "PyCounter-macOS.zip")
	if err := PublishMacOS(context.Background(), binDir, bundle, macOut, prod, "", "", nil); err != nil {
		t.Fatalf("PublishMacOS for Python+SQLite failed: %v", err)
	}
	if err := VerifyMacOSPackage(context.Background(), macOut); err != nil {
		t.Fatalf("VerifyMacOSPackage failed: %v", err)
	}
}
