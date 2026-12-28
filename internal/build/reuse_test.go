package build

import (
	"context"
	"os"
	"path/filepath"
	"project2app/internal/detect"
	"testing"
)

func TestIndependentReuse(t *testing.T) {
	suite := os.Getenv("P2A_SUITE")
	if suite == "" {
		t.Skip("needs sample JAR")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "inputs")
	if e := os.CopyFS(root, os.DirFS(filepath.Join(suite, "http8"))); e != nil {
		t.Fatal(e)
	}
	web := filepath.Join(root, "web", "index.html")
	put(t, web, "one")
	opts := Options{Choices: detect.Choices{Jar: "app.jar", Frontend: "web", JVM: "8"}, Offline: true}
	run := func(name string, expected int) {
		t.Helper()
		out := filepath.Join(dir, name)
		rep, e := Run(context.Background(), root, out, opts)
		if e != nil || len(rep.Reused) != expected {
			t.Fatalf("%s: %v, reused %v", name, e, rep.Reused)
		}
		opts.Previous = out
	}
	run("initial", 0)
	run("same", 2)
	put(t, web, "two")
	run("web", 1)
	if b, e := os.ReadFile(filepath.Join(opts.Previous, "web/index.html")); e != nil || string(b) != "two" {
		t.Fatal("old web assets")
	}
	put(t, filepath.Join(opts.Previous, "app.jar"), "corrupt")
	run("damaged", 0)
	opts.Expected = "different"
	run("untrusted", 0)
	opts.Expected = ""
	opts.Offline = false
	run("changed-options", 0)
}
func TestGradleWrapperReuseWithoutGlobalGradle(t *testing.T) {
	jdk := t.TempDir()
	put(t, filepath.Join(jdk, "release"), `JAVA_VERSION="17.0.10"`+"\n")
	put(t, filepath.Join(jdk, "bin/java"), "#!/bin/sh\n")
	t.Setenv("P2A_JAVA17", jdk)
	t.Setenv("P2A_PORTABLE", t.TempDir())
	t.Setenv("PATH", t.TempDir())

	rep := Report{
		Project: detect.Project{
			Version: detect.Version,
			Adapt:   &detect.Plan{Tool: "gradle", Wrapper: true, Runtime: 17, WebScript: "static"},
		},
		Inputs: []Entry{{Path: "server/gradlew", SHA256: "abc", Bytes: 10}},
	}
	(Options{Offline: false}).plan(context.Background(), &rep)
	if rep.JavaKey == "" {
		t.Fatal("expected incremental reuse key for online Gradle wrapper without global gradle")
	}
	repOffline := Report{
		Project: rep.Project,
		Inputs:  rep.Inputs,
	}
	(Options{Offline: true}).plan(context.Background(), &repOffline)
	if repOffline.JavaKey != "" {
		t.Fatal("offline Gradle build without global gradle should not compute reuse key")
	}
}
