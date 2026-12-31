package build

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runcask/internal/detect"
	"runcask/internal/jvm"
	"runtime"
	"strings"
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

func TestNodePrebuiltOutput(t *testing.T) {
	if jvm.FindNode() == "" {
		t.Skip("node needed")
	}
	root := t.TempDir()
	for _, rel := range []string{"dist/main.js", "dist/other.js", "build/unused.js"} {
		name := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte("console.log('ok')"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte("{\"main\":\"dist/main.js\"}"), 0600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "local", "nested", "bundle")
	if _, err := Run(t.Context(), root, out, Options{Offline: true}); err != nil {
		t.Fatal(err)
	}
	if err := Verify(out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "node-app", "dist", "other.js")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "node-app", "build", "unused.js")); !os.IsNotExist(err) {
		t.Fatal("unrelated output included")
	}
}

func TestExcludeLocalProjectState(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	private := []string{"db.sqlite3", "shop.DB", "demo.sqlite-wal", "demo.sqlite-shm", "db.sqlite3-journal", ".npmrc", ".yarnrc.yml", ".pypirc", ".netrc", ".env.local", "data.mv.db", "data.trace.db"}
	for _, name := range append(private, "server.js", "db.sqlite.js") {
		if err := os.WriteFile(filepath.Join(src, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := copyPolyglotTree(t.Context(), src, dst, true, ""); err != nil {
		t.Fatal(err)
	}
	for _, name := range private {
		if _, err := os.Stat(filepath.Join(dst, name)); !os.IsNotExist(err) {
			t.Errorf("delivered local file %s", name)
		}
	}
	for _, name := range []string{"server.js", "db.sqlite.js"} {
		if _, err := os.Stat(filepath.Join(dst, name)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStaticWebRejectsPrivateFiles(t *testing.T) {
	for _, name := range []string{"app.py", "db.sqlite3", "local.db-wal", ".yarnrc.yml", ".env.local"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, name), []byte("fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := copyTree(t.Context(), dir, t.TempDir(), false); err == nil {
				t.Fatal("private web asset accepted")
			}
		})
	}
}

func TestRejectStaleBundleWithLocalData(t *testing.T) {
	root := t.TempDir()
	app := filepath.Join(root, "python-app")
	if err := os.Mkdir(app, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"server.py", "db.sqlite3"} {
		if err := os.WriteFile(filepath.Join(app, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	p := detect.Project{Adapt: &detect.Plan{Tool: "python", Framework: "python", StartFile: "server.py"}}
	if err := checkPolyglotBundle(root, p); err == nil {
		t.Fatal("stale payload accepted")
	}
}

func TestPythonManifestPortable(t *testing.T) {
	py := jvm.FindPython()
	if py == "" || exec.CommandContext(t.Context(), py, "-m", "pip", "--version").Run() != nil {
		t.Skip("requires Python and pip")
	}
	t.Setenv("PIP_CONFIG_FILE", os.DevNull)
	t.Setenv("PIP_DISABLE_PIP_VERSION_CHECK", "1")
	dir := t.TempDir()
	root := filepath.Join(dir, "src")
	put(t, filepath.Join(root, "server.py"), "print('ok')")
	put(t, filepath.Join(root, "requirements.txt"), "--no-index\n")
	out := filepath.Join(dir, "bundle")
	r, err := Run(t.Context(), root, out, Options{Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Steps) != 1 || !strings.Contains(r.Steps[0].Command, "--no-index") || !strings.HasPrefix(r.Python, "Python 3") || strings.Contains(r.Maven, "Python") {
		t.Fatalf("bad report: %v %q", r.Steps, r.Python)
	}
	b, err := os.ReadFile(filepath.Join(out, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), ".runcask-") || strings.Contains(string(b), filepath.Base(dir)) || strings.Contains(string(b), py) {
		t.Fatal("manifest contains a private path")
	}
}

func TestPythonDependencyMetadata(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "demo.dist-info/direct_url.json"), "{}")
	put(t, filepath.Join(dir, "demo.dist-info/METADATA"), "Name: demo")
	if err := sanitizeBundleTree(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "demo.dist-info/direct_url.json")); !os.IsNotExist(err) {
		t.Fatal("direct_url.json retained")
	}
	if _, err := os.Stat(filepath.Join(dir, "demo.dist-info/METADATA")); err != nil {
		t.Fatal(err)
	}
}

func TestNativeDependencyNotice(t *testing.T) {
	for _, tc := range []struct{ tool, file, version string }{
		{"python", "python-deps/core/_core.cpython-311-darwin.so", "3.11"},
		{"python", "python-app/driver.pyd", "3.11"},
		{"node", "node-app/node_modules/driver/Release/driver.node", "v22"},
	} {
		r := Report{Project: detect.Project{Adapt: &detect.Plan{Tool: tc.tool}}, Node: "v22", Python: "Python 3.11", Files: []Entry{{Path: "web/unrelated.node"}, {Path: "node-app/server.js"}, {Path: "python-app/app.py"}}}
		r.noteNativeModules()
		if len(r.Project.Findings) != 0 {
			t.Fatal("flagged a portable application")
		}
		r.Files = append(r.Files, Entry{Path: tc.file})
		r.noteNativeModules()
		if len(r.Project.Findings) != 1 {
			t.Fatal("missing warning")
		}
		f := r.Project.Findings[0]
		if f.File != tc.file || f.Code != "NATIVE_MODULES" || !strings.Contains(f.Message, runtime.GOOS+"/"+runtime.GOARCH) || !strings.Contains(f.Message, tc.version) || !r.Project.Ready() {
			t.Fatalf("bad warning %+v", f)
		}
	}
}

func TestNodeManagerLocalPaths(t *testing.T) {
	root, dest := t.TempDir(), t.TempDir()
	for _, f := range []string{".modules.yaml", ".package-lock.json", ".yarn-integrity", ".yarn-state.yml", ".pnpm-workspace-state-v1.json"} {
		put(t, filepath.Join(root, "node_modules", f), "local installation state")
		put(t, filepath.Join(root, "packages/widget/node_modules", f), "local installation state")
	}
	for _, f := range []string{"server.js", "package-lock.json", "node_modules/lib/package.json", "packages/widget/node_modules/lib/index.js"} {
		put(t, filepath.Join(root, f), "fixture")
	}
	if err := copyNodeTree(t.Context(), root, dest, ""); err != nil {
		t.Fatal(err)
	}
	files, err := inventory(dest)
	if err != nil || len(files) != 4 {
		t.Fatal(files, err)
	}
	for _, f := range files {
		if nodeInstallState(filepath.Base(f.Path)) {
			t.Errorf("retained manager state %s", f.Path)
		}
	}
}
