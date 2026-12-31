package build

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runcask/internal/detect"
	"runtime"
	"strings"
	"testing"
)

func put(t *testing.T, name, body string) {
	t.Helper()
	if e := os.MkdirAll(filepath.Dir(name), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(name, []byte(body), 0600); e != nil {
		t.Fatal(e)
	}
}
func TestPaths(t *testing.T) {
	d := t.TempDir()
	root := filepath.Join(d, "demo 项目")
	put(t, filepath.Join(root, "input"), "old")
	alias := filepath.Join(d, "alias")
	if e := os.Symlink(root, alias); e != nil {
		t.Skip(e)
	}
	for _, dst := range []string{root, filepath.Join(root, "out"), filepath.Join(alias, "other"), filepath.Join(root, "input"), ""} {
		if _, e := outputPath(root, dst); e == nil {
			t.Fatal(dst)
		}
	}
	if _, e := outputPath(root, filepath.Join(d, "新目录")); e != nil {
		t.Fatal(e)
	}
}
func TestFreshOutputParents(t *testing.T) {
	d := t.TempDir()
	root := filepath.Join(d, "项目")
	put(t, filepath.Join(root, "input"), "original")
	for _, src := range []string{root, filepath.Join(d, "alias")} {
		if src != root {
			if err := os.Symlink(root, src); err != nil {
				t.Log("symlink check unavailable", err)
				continue
			}
		}
		if _, err := Run(t.Context(), root, filepath.Join(src, "local", "new", "bundle"), Options{}); err == nil || !strings.Contains(err.Error(), "OUT_INSIDE") {
			t.Fatal(src, err)
		}
		if _, err := os.Lstat(filepath.Join(root, "local")); !os.IsNotExist(err) {
			t.Fatal("created a directory inside the input tree", err)
		}
	}
	put(t, filepath.Join(d, "file"), "unchanged")
	if _, err := outputPath(root, filepath.Join(d, "file", "missing", "bundle")); err == nil || !strings.Contains(err.Error(), "OUT_PARENT") {
		t.Fatal(err)
	}
	out := filepath.Join(d, "local", "new", "bundle")
	if _, err := outputPath(root, out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(d, "local")); !os.IsNotExist(err) {
		t.Fatal("path check modified the disk", err)
	}
}

func TestStage(t *testing.T) {
	d := t.TempDir()
	dest := t.TempDir()
	for _, name := range []string{"frontend/node_modules/stale", "frontend/dist/stale", "backend/target/old", "frontend/.env.local", "frontend/.env.production", "backend/pom.xml"} {
		put(t, filepath.Join(d, name), "x")
	}
	if e := stage(d, dest); e != nil {
		t.Fatal(e)
	}
	entries, e := inventory(dest)
	if e != nil || len(entries) != 2 {
		t.Fatal(entries, e)
	}
	if e := os.Symlink(d, filepath.Join(d, "backend", "link")); e != nil {
		t.Skip(e)
	}
	if stage(d, t.TempDir()) == nil {
		t.Fatal("symlink")
	}
}
func TestWeb(t *testing.T) {
	d := t.TempDir()
	put(t, filepath.Join(d, "index.html"), "<script src='/static/js/app.js?rev=4'></script>")
	if checkWeb(d) == nil {
		t.Fatal("missing JS")
	}
	put(t, filepath.Join(d, "static/js/app.js"), "ok")
	if e := checkWeb(d); e != nil {
		t.Fatal(e)
	}
	put(t, filepath.Join(d, "index.html"), "<script src='https://example.org/remote.js'></script>")
	if checkWeb(d) == nil {
		t.Fatal("external JS")
	}
}
func TestRespectsExistingOutput(t *testing.T) {
	root, dest := t.TempDir(), t.TempDir()
	put(t, filepath.Join(dest, "keep"), "content")
	_, e := Run(context.Background(), root, dest, Options{})
	if e == nil || !strings.Contains(e.Error(), "OUT_EXISTS") {
		t.Fatal(e)
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "keep")); string(b) != "content" {
		t.Fatal("overwritten")
	}
}
func TestTampering(t *testing.T) {
	d := t.TempDir()
	for _, name := range []string{"app.jar", "web/index.html", "sql/init.sql"} {
		put(t, filepath.Join(d, name), "x")
	}
	items, e := inventory(d)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(Report{Project: detect.Project{Version: detect.Version}, Files: items})
	put(t, filepath.Join(d, "manifest.json"), string(b))
	if e := Verify(d); e != nil {
		t.Fatal(e)
	}
	put(t, filepath.Join(d, "web/index.html"), "y")
	if Verify(d) == nil {
		t.Fatal("same size, modified file accepted")
	}
}
func TestCleanupOnFailure(t *testing.T) {
	src, d := t.TempDir(), t.TempDir()
	put(t, filepath.Join(src, "frontend", "package.json"), "{}")
	_, err := Run(context.Background(), src, filepath.Join(d, "bundle"), Options{})
	files, e := os.ReadDir(d)
	if err == nil || e != nil || len(files) != 0 {
		t.Fatal(files, err, e)
	}
}
func TestRejectLinkedEntries(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "data"), "abc")
	if e := os.Symlink("data", filepath.Join(root, "linked")); e != nil {
		t.Skip(e)
	}
	if _, e := inventory(root); e == nil {
		t.Fatal("linked file accepted")
	}
}
func TestStagePreservesSrcSubdirsAndExecBit(t *testing.T) {
	d := t.TempDir()
	dest := t.TempDir()
	for _, name := range []string{
		"backend/src/main/java/com/acme/logs/LogService.java",
		"backend/src/main/java/com/acme/target/Target.java",
		"backend/src/main/java/com/acme/build/Builder.java",
		"backend/target/stale.class",
		"backend/mod/build/out.class",
		"backend/logs/app.log",
		"frontend/src/views/logs/index.vue",
		"frontend/src/pages/dist/view.vue",
		"frontend/dist/stale.js",
		"backend/pom.xml",
	} {
		put(t, filepath.Join(d, name), "x")
	}
	gradlew := filepath.Join(d, "backend", "gradlew")
	put(t, gradlew, "#!/bin/sh\n")
	if e := os.Chmod(gradlew, 0755); e != nil {
		t.Fatal(e)
	}
	if e := stage(d, dest); e != nil {
		t.Fatal(e)
	}
	for _, want := range []string{
		"backend/src/main/java/com/acme/logs/LogService.java",
		"backend/src/main/java/com/acme/target/Target.java",
		"backend/src/main/java/com/acme/build/Builder.java",
		"frontend/src/views/logs/index.vue",
		"frontend/src/pages/dist/view.vue",
		"backend/gradlew",
		"backend/pom.xml",
	} {
		if _, e := os.Stat(filepath.Join(dest, want)); e != nil {
			t.Fatalf("missing expected source file %s: %v", want, e)
		}
	}
	for _, skip := range []string{
		"backend/target/stale.class",
		"backend/mod/build/out.class",
		"backend/logs/app.log",
		"frontend/dist/stale.js",
	} {
		if _, e := os.Stat(filepath.Join(dest, skip)); !os.IsNotExist(e) {
			t.Fatalf("expected skipped output file %s", skip)
		}
	}
	if runtime.GOOS != "windows" {
		st, e := os.Stat(filepath.Join(dest, "backend/gradlew"))
		if e != nil || st.Mode().Perm() != 0700 {
			t.Fatalf("expected gradlew mode 0700, got %v (%v)", st, e)
		}
		st, e = os.Stat(filepath.Join(dest, "backend/pom.xml"))
		if e != nil || st.Mode().Perm() != 0600 {
			t.Fatalf("expected pom.xml mode 0600, got %v (%v)", st, e)
		}
	}
}
