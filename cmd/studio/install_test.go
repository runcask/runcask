package main

import (
	"context"
	"os"
	"path/filepath"
	"runcask/internal/detect"
	"runcask/internal/jvm"
	"runtime"
	"slices"
	"testing"
)

func TestInstallPlan(t *testing.T) {
	checks := []check{{Label: "npm"}, {Label: "node"}, {Label: "mvn", OK: true}, {Label: "mysql"}, {Label: "mysqld"}, {Label: "Java 8"}, {Label: "JDK 8"}, {Label: "jre21.zip"}, {Label: "other"}}
	plan := repairPlan(checks, true)
	if !slices.Equal(plan, []string{"node", "mysql@8.4", "jdk8", "jre21.zip"}) {
		t.Fatal(plan)
	}
	if _, err := prepareCommand(context.Background(), "", "brew", "unexpected"); err == nil {
		t.Fatal("arbitrary package accepted")
	}
	if _, err := prepareCommand(context.Background(), "", "", "node"); err == nil {
		t.Fatal("missing installer")
	}
	if runtime.GOOS != "darwin" {
		return
	}
	dir := t.TempDir()
	helper := filepath.Join(dir, "brew")
	if e := os.WriteFile(helper, []byte("#!/bin/sh\ntest \"$1 $2 $3\" = 'install --formula node' && test \"$HOMEBREW_NO_AUTO_UPDATE\" = 1\n"), 0700); e != nil {
		t.Fatal(e)
	}
	cmd, e := prepareCommand(context.Background(), dir, helper, "node")
	if e != nil || cmd.Run() != nil {
		t.Fatal("invalid installation arguments")
	}
	s := library(t)
	if s.do("installTools", "maven,forged") == nil {
		t.Fatal("unconfirmed plan")
	}
}

func TestLocalRepair(t *testing.T) {
	suite := os.Getenv("P2A_SUITE")
	if suite == "" || runtime.GOOS != "darwin" {
		t.Skip("needs Mac runtime fixtures")
	}
	src := jvm.Windows(os.Getenv("P2A_WINDOWS_DEPS"), 8)
	if !regular(src) {
		t.Skip("no JRE8 fixture")
	}
	java := jvm.Home(8, "")
	if !executable(filepath.Join(java, "bin/java")) {
		t.Skip("no Java8 fixture")
	}
	temp := t.TempDir()
	t.Setenv("P2A_RUNTIMES", filepath.Join(temp, "runtimes"))
	t.Setenv("P2A_JAVA8", java)
	t.Setenv("JAVA_HOME", os.Getenv("JAVA_HOME"))
	t.Setenv("PATH", temp+":"+os.Getenv("PATH"))
	// Make the real installer fetch a local fixture instead of visiting the network.
	helper := filepath.Join(temp, "curl")
	if e := os.WriteFile(helper, []byte("#!/bin/sh\nwhile [ \"$#\" -gt 0 ]; do if [ \"$1\" = -o ]; then exec /bin/cp \"$FIXTURE_ARCHIVE\" \"$2\"; fi; shift; done; exit 2\n"), 0700); e != nil {
		t.Fatal(e)
	}
	s := library(t)
	if e := os.Symlink(filepath.Join(filepath.Dir(suite), "tools"), filepath.Join(s.base, "tools")); e != nil {
		t.Fatal(e)
	}
	if e := s.dispatch(request{Action: "add", Source: filepath.Join(suite, "http8"), Title: "Test", Version: "1.0", Choices: detect.Choices{Jar: "app.jar", JVM: "8"}}); e != nil {
		t.Fatal(e)
	}
	if !slices.Equal(s.v.Install, []string{"jre8.zip"}) {
		t.Fatal("unexpected installation plan", s.v.Install)
	}
	t.Setenv("FIXTURE_ARCHIVE", helper)
	if s.install(context.Background(), "jre8.zip") == nil || regular(filepath.Join(jvm.Cache(), "jre8.zip")) {
		t.Fatal("accepted changed archive")
	}
	t.Setenv("FIXTURE_ARCHIVE", src)
	if err := s.install(context.Background(), "jre8.zip"); err != nil || len(s.v.Install) != 0 || !regular(filepath.Join(jvm.Cache(), "jre8.zip")) {
		t.Fatal("repair failed", err)
	}
}

func TestStudioChecksRejectCorruptRuntimeArchive(t *testing.T) {
	s := library(t)
	deps := filepath.Join(s.base, "Windows-C2C", "deps")
	if err := os.MkdirAll(deps, 0700); err != nil {
		t.Fatal(err)
	}
	// Codex reproducer: 9-byte corrupt jre.zip must NOT show OK in Studio checks!
	if err := os.WriteFile(filepath.Join(deps, "jre.zip"), []byte("corrupted"), 0600); err != nil {
		t.Fatal(err)
	}
	s.inspect()
	found := false
	for _, c := range s.v.Checks {
		if c.Label == "jre.zip" {
			found = true
			if c.OK {
				t.Fatalf("studio checks marked 9-byte corrupt jre.zip as OK: %+v", c)
			}
		}
	}
	if !found {
		t.Fatalf("jre.zip check missing from studio checks: %+v", s.v.Checks)
	}
}
