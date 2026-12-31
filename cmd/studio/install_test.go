package main

import (
	"context"
	"os"
	"path/filepath"
	"runcask/internal/detect"
	"runcask/internal/jvm"
	"runcask/internal/runtimefetch"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestInstallPlan(t *testing.T) {
	checks := []check{{Label: "npm"}, {Label: "node"}, {Label: "mvn", OK: true}, {Label: "mysql"}, {Label: "mysqld"}, {Label: "Java 8"}, {Label: "JDK 8"}, {Label: "jre21.zip"}, {Label: "other"}}
	plan := repairPlan(checks, true)
	wantPlan := []string{"node", "mysql@8.4", "jdk8", "jre21.zip"}
	if runtime.GOOS == "windows" {
		wantPlan = []string{"win-mysql-preview", "jre21.zip"}
	}
	if !slices.Equal(plan, wantPlan) {
		t.Fatalf("repairPlan = %v, want %v", plan, wantPlan)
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
			if c.OK || !c.Corrupt {
				t.Fatalf("studio checks did not flag 9-byte corrupt jre.zip as Corrupt: %+v", c)
			}
		}
	}
	if !found {
		t.Fatalf("jre.zip check missing from studio checks: %+v", s.v.Checks)
	}
	if !slices.Contains(s.v.CorruptInstall, "jre.zip") {
		t.Fatalf("expected jre.zip in CorruptInstall, got %v", s.v.CorruptInstall)
	}
	// Without explicit BackupCorrupt confirmation, installTools MUST refuse to overwrite corrupt file!
	if err := s.dispatch(request{Action: "installTools", ID: joinPlan(s.v.Install), Project: s.v.Book.Active, BackupCorrupt: false}); err == nil {
		t.Fatal("dispatch allowed installTools on corrupt archive without BackupCorrupt confirmation")
	}
}

func joinPlan(items []string) string {
	out := ""
	for i, s := range items {
		if i > 0 {
			out += ","
		}
		out += s
	}
	return out
}

func TestCorruptRuntimeBackupAndRedownload(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	realJRE := filepath.Join("..", "..", "Windows-C2C", "deps", "jre.zip")
	if _, err := os.Stat(realJRE); err != nil {
		t.Skip("requires local Windows-C2C/deps/jre.zip")
	}
	scriptSrc := filepath.Join("..", "..", "tools", "windows-deps.sh")
	scriptBody, err := os.ReadFile(scriptSrc)
	if err != nil {
		t.Fatal(err)
	}

	s := library(t)
	// Test BOTH top-level tools/windows-deps.sh and Runcask.app/Contents/Resources/windows-deps.sh fallback!
	resScript := filepath.Join(s.base, "Runcask.app", "Contents", "Resources", "windows-deps.sh")
	if err := os.MkdirAll(filepath.Dir(resScript), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(resScript, scriptBody, 0700); err != nil {
		t.Fatal(err)
	}
	depsDir := filepath.Join(s.base, "Windows-C2C", "deps")
	if err := os.MkdirAll(depsDir, 0700); err != nil {
		t.Fatal(err)
	}
	corruptPath := filepath.Join(depsDir, "jre.zip")
	if err := os.WriteFile(corruptPath, []byte("corrupted"), 0600); err != nil {
		t.Fatal(err)
	}

	// Stage valid official jre.zip in P2A_DOWNLOADS so no network access is needed.
	downloads := t.TempDir()
	absRealJRE, err := filepath.Abs(realJRE)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(absRealJRE, filepath.Join(downloads, "jre.zip")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("P2A_DOWNLOADS", downloads)
	t.Setenv("P2A_DEPS", depsDir)

	// 1. prepareCommandWithOptions(backupCorrupt=false) MUST fail and keep original 9-byte file untouched!
	cmdNoBackup, err := prepareCommandWithOptions(t.Context(), s.base, "", "jre.zip", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := cmdNoBackup.Run(); err == nil {
		t.Fatal("windows-deps.sh overwrote corrupt jre.zip without --backup-corrupt")
	}
	if b, err := os.ReadFile(corruptPath); err != nil || string(b) != "corrupted" {
		t.Fatalf("corrupt jre.zip was altered without --backup-corrupt: %q %v", b, err)
	}

	// 2. prepareCommandWithOptions(backupCorrupt=true) MUST verify download, back up 9-byte file, and install valid jre.zip!
	cmdBackup, err := prepareCommandWithOptions(t.Context(), s.base, "", "jre.zip", true)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := cmdBackup.CombinedOutput(); err != nil {
		t.Fatalf("windows-deps.sh --backup-corrupt failed: %v\n%s", err, string(out))
	}
	backups, _ := filepath.Glob(filepath.Join(depsDir, "jre.zip.corrupt-*"))
	if len(backups) != 1 {
		t.Fatalf("expected 1 backed-up corrupt jre.zip, got %v", backups)
	}
	if b, err := os.ReadFile(backups[0]); err != nil || string(b) != "corrupted" {
		t.Fatalf("backed-up corrupt file contents mismatch: %q %v", b, err)
	}
	// Verify Studio checks now pass for jre.zip!
	s.inspect()
	for _, c := range s.v.Checks {
		if c.Label == "jre.zip" && (!c.OK || c.Corrupt) {
			t.Fatalf("jre.zip still failing after backup-and-redownload: %+v", c)
		}
	}
	if slices.Contains(s.v.CorruptInstall, "jre.zip") {
		t.Fatalf("jre.zip still listed in CorruptInstall after repair: %v", s.v.CorruptInstall)
	}
}

func TestWindowsRepairPlanMapping(t *testing.T) {
	cases := map[string]string{
		"jre.zip":          "jre.zip",
		"mysql.zip":        "mysql.zip",
		"mysql":            "win-mysql-preview",
		"mysqld":           "win-mysql-preview",
		"Garnet 缓存":        "win-cache-preview",
		"JDBC h2":          "h2",
		"JDBC sqlite":      "sqlite",
		"JDBC postgresql":  "postgresql",
		"PostgreSQL 17":    "postgresql",
		"pg17-windows.txz": "postgresql",
		"gradle":           "gradle",
		"gradle9":          "gradle9",
		"JDK 17":           "",
	}
	for label, want := range cases {
		if got := repairItemForOS(label, false, "windows"); got != want {
			t.Fatalf("repairItemForOS(%q, windows) = %q, want %q", label, got, want)
		}
	}
}

func TestStudioPortableCorruptDetectionForWindows(t *testing.T) {
	depsReal := filepath.Join("..", "..", "Windows-C2C", "deps")
	for _, req := range []string{"mysql.zip", "dotnet.zip", "win-x64-based-readytorun.zip"} {
		if _, err := os.Stat(filepath.Join(depsReal, req)); err != nil {
			t.Skipf("requires local %s", req)
		}
	}
	absDeps, err := filepath.Abs(depsReal)
	if err != nil {
		t.Fatal(err)
	}
	portable := t.TempDir()
	if err := runtimefetch.EnsureWinMySQLPreview(t.Context(), absDeps, portable, runtimefetch.Options{DepsDir: absDeps, PortableDir: portable}); err != nil {
		t.Fatal(err)
	}
	if err := runtimefetch.EnsureWinCachePreview(t.Context(), absDeps, portable, runtimefetch.Options{DepsDir: absDeps, PortableDir: portable}); err != nil {
		t.Fatal(err)
	}

	// 1. Corrupt mysqld.exe to 0 bytes -> checkPortableRuntime MUST mark Corrupt=true!
	mysqld := filepath.Join(portable, "mysql84", "bin", "mysqld.exe")
	if err := os.Truncate(mysqld, 0); err != nil {
		t.Fatal(err)
	}
	cMySQL := check{Group: "运行", Label: "mysqld", Info: mysqld, OK: false}
	checkPortableRuntime(&cMySQL, "win-mysql-preview", portable, "windows")
	if cMySQL.OK || !cMySQL.Corrupt {
		t.Fatalf("expected 0-byte mysqld.exe to be marked Corrupt, got %+v", cMySQL)
	}

	// 2. Delete Garnet's lua54.dll while GarnetServer.exe still exists -> MUST flip OK->false & Corrupt->true!
	garnetExe := filepath.Join(portable, "garnet", "GarnetServer.exe")
	if err := os.Remove(filepath.Join(portable, "garnet", "lua54.dll")); err != nil {
		t.Fatal(err)
	}
	cCache := check{Group: "运行", Label: "Garnet 缓存", Info: garnetExe, OK: true}
	checkPortableRuntime(&cCache, "win-cache-preview", portable, "windows")
	if cCache.OK || !cCache.Corrupt || !strings.Contains(cCache.Info, "lua54.dll") {
		t.Fatalf("expected missing lua54.dll to mark Garnet Corrupt, got %+v", cCache)
	}
}
