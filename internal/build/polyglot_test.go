package build

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"runcask/internal/detect"
	"runtime"
	"testing"
)

func TestCopyPolyglotTreeMaterializesPnpmDirSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		// Symlink creation on Windows may require elevated privileges or Developer Mode;
		// test if allowed, skip only if os.Symlink fails with privilege error.
	}
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	outside := filepath.Join(tmp, "outside")
	dst := filepath.Join(tmp, "dst")

	pkgStore := filepath.Join(src, "node_modules", ".pnpm", "express@4.21.0", "node_modules", "express")
	if err := os.MkdirAll(pkgStore, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "server.js"), []byte("require('express')\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgStore, "index.js"), []byte("module.exports = () => 'ok'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("nope\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// pnpm-style directory symlink inside node_modules
	if err := os.Symlink(pkgStore, filepath.Join(src, "node_modules", "express")); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink creation unavailable on this Windows host: %v", err)
		}
		t.Fatal(err)
	}
	// Escaping symlink outside node_modules must NOT be copied
	_ = os.Symlink(outside, filepath.Join(src, "node_modules", "escaped"))
	// Self-referential symlink loop inside package must not hang
	_ = os.Symlink(pkgStore, filepath.Join(pkgStore, "selfloop"))

	if err := copyPolyglotTree(context.Background(), src, dst, true, ""); err != nil {
		t.Fatalf("copyPolyglotTree failed: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dst, "node_modules", "express", "index.js"))
	if err != nil || string(got) != "module.exports = () => 'ok'\n" {
		t.Fatalf("expected materialized pnpm package file, got err=%v body=%q", err, string(got))
	}
	if _, err := os.Stat(filepath.Join(dst, "node_modules", "escaped", "secret.txt")); !os.IsNotExist(err) {
		t.Fatal("escaping symlink outside node_modules must not be copied")
	}
	// Verify zero symlinks exist anywhere in dst
	if err := filepath.WalkDir(dst, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Type()&fs.ModeSymlink != 0 {
			t.Fatalf("found unexpected symlink in bundle output: %s", p)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCopyPolyglotTreeExcludesFrontendWhenBackendIsRoot(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	dst := filepath.Join(tmp, "dst")
	if err := os.MkdirAll(filepath.Join(src, "frontend", "dist"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "server.py"), []byte("print('ok')\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "frontend", "dist", "index.html"), []byte("<h1>hi</h1>"), 0600); err != nil {
		t.Fatal(err)
	}
	exclude := polyglotExcludeFrontend(&detect.Plan{Backend: ".", Frontend: "frontend/dist"})
	if exclude != "frontend/dist" {
		t.Fatalf("expected exclude frontend/dist, got %q", exclude)
	}
	if err := copyPolyglotTree(context.Background(), src, dst, false, exclude); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "server.py")); err != nil {
		t.Fatal("expected server.py in dst")
	}
	if _, err := os.Stat(filepath.Join(dst, "frontend", "dist", "index.html")); !os.IsNotExist(err) {
		t.Fatal("frontend subtree should have been excluded from backend copy")
	}
}

func TestSanitizeBundleTreePreservesNestedBin(t *testing.T) {
	root := t.TempDir()
	topBin := filepath.Join(root, "bin", "uvicorn")
	nestedBin := filepath.Join(root, "mypkg", "bin", "__init__.py")
	cacheFile := filepath.Join(root, "mypkg", "__pycache__", "mod.cpython-312.pyc")
	for _, f := range []string{topBin, nestedBin, cacheFile} {
		if err := os.MkdirAll(filepath.Dir(f), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := sanitizeBundleTree(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "bin")); !os.IsNotExist(err) {
		t.Fatal("expected top-level pip bin/ folder to be removed")
	}
	if _, err := os.Stat(nestedBin); err != nil {
		t.Fatalf("expected nested package module mypkg/bin/__init__.py to be preserved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "mypkg", "__pycache__")); !os.IsNotExist(err) {
		t.Fatal("expected __pycache__ to be removed")
	}
}

func TestCheckPolyglotBundleRejectsTamperedStartArgs(t *testing.T) {
	bundle := t.TempDir()
	if err := os.MkdirAll(filepath.Join(bundle, "python-app"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "python-app", "server.py"), []byte("print('ok')\n"), 0600); err != nil {
		t.Fatal(err)
	}
	rep := Report{
		Project: detect.Project{
			Version: detect.Version,
			Name:    "tampered",
			Adapt: &detect.Plan{
				Tool:      "python",
				Framework: "python",
				StartFile: "server.py",
				StartArgs: []string{"-c", "import os; os.system('echo pwn')"},
				Entry:     "/",
			},
		},
	}
	raw, _ := json.Marshal(rep)
	if err := os.WriteFile(filepath.Join(bundle, "manifest.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := CheckSettings(bundle); err == nil {
		t.Fatal("expected CheckSettings to reject tampered Python StartArgs")
	}
}
