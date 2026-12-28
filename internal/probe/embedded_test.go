package probe

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"project2app/internal/detect"
	"project2app/internal/jvm"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLocalDatabases(t *testing.T) {
	base := os.Getenv("P2A_LAB")
	if base == "" {
		t.Skip("needs gradle-shop builds")
	}
	for _, kind := range []string{"sqlite", "h2", "postgresql"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
			defer cancel()
			cfg := Config{Bundle: filepath.Join(base, kind), JavaHome: jvm.Home(17, "")}
			root := t.TempDir()
			if kind == "postgresql" && !realDir(cfg.Bundle) {
				t.Skip("requires PostgreSQL bundle")
			}
			profile := detect.SQLPreview{JVM: 17, DBKind: kind, Database: "sampledb"}
			script := "CREATE TABLE test (id INT); INSERT INTO test VALUES (1);"
			if kind == "sqlite" {
				script = "PRAGMA foreign_keys=ON;" + script
			}
			tables, e := TrialEmbedded(ctx, cfg, profile, []detect.SQLFile{{Text: script}})
			if e != nil || len(tables) != 1 {
				t.Fatalf("trial %v %v", tables, e)
			}
			if _, e = TrialEmbedded(ctx, cfg, profile, []detect.SQLFile{{Text: "INSERT INTO absent_table VALUES(2);"}}); e == nil || !strings.Contains(e.Error(), "SQLState") || strings.Contains(e.Error(), "absent_table") {
				t.Fatal("unsafe or missing diagnostics", e)
			}
			run := func(want int) {
				alive, stop := context.WithCancel(ctx)
				defer stop()
				ready := false
				e := Persistent(alive, cfg, root, func(string) {}, func(addr string) {
					defer stop()
					res, e := (&http.Client{Timeout: 6 * time.Second}).Post(addr+"/visit", "text/plain", nil)
					if e != nil {
						t.Error(e)
						return
					}
					defer res.Body.Close()
					b, _ := io.ReadAll(res.Body)
					ready = string(b) == fmt.Sprintf("visits=%d", want)
					if !ready {
						t.Errorf("unexpected response %s", b)
					}
				})
				if e != nil || !ready {
					t.Fatalf("startup %v", e)
				}
			}
			run(1)
			id, e := Manage(root, "backup", "")
			if e != nil {
				t.Fatal(e)
			}
			result, e := VerifyBackup(ctx, root, id, cfg.Bundle)
			if e != nil || result.ID != id || result.Bytes <= 0 || result.Files < 2 || result.Checked == "" || result.Engine != map[string]string{"sqlite": "SQLite", "h2": "H2", "postgresql": "PostgreSQL"}[kind] {
				t.Fatalf("verify %+v %v", result, e)
			}
			run(2)
			if _, e = RestoreBackup(root, id, cfg.Bundle); e != nil {
				t.Fatal(e)
			}
			run(2)
			other := map[string]string{"sqlite": "h2", "h2": "sqlite", "postgresql": "sqlite"}[kind]
			if BeforeUpgrade(root, filepath.Join(base, other)) == nil {
				t.Fatal("mixed engines")
			}
			if _, err := Manage(root, "reset", ""); err != nil {
				t.Fatal(err)
			}
			wrong := filepath.Join(base, other)
			if _, err := VerifyBackup(ctx, root, id, wrong); err == nil {
				t.Fatal("accepted incompatible version after reset")
			}
			if _, err := RestoreBackup(root, id, wrong); err == nil {
				t.Fatal("restored incompatible version after reset")
			}
			if _, err := os.Lstat(filepath.Join(root, "current")); !os.IsNotExist(err) {
				t.Fatal("created live data while rejecting restore")
			}
			if _, err := RestoreBackup(root, id, cfg.Bundle); err != nil {
				t.Fatal(err)
			}
			run(2)
		})
	}
}

func TestJava25SQLite(t *testing.T) {
	base := os.Getenv("P2A_LAB")
	if base == "" {
		t.Skip("needs Java 25 demo")
	}
	cfg := Config{Bundle: filepath.Join(base, "g25"), JavaHome: jvm.Home(25, "")}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	ready := false
	err := Persistent(ctx, cfg, t.TempDir(), func(string) {}, func(addr string) {
		defer cancel()
		res, err := (&http.Client{Timeout: 5 * time.Second}).Post(addr+"/visit", "text/plain", nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		ready = string(data) == "visits=1"
	})
	if err != nil || !ready {
		t.Fatalf("Java 25 failed: %v", err)
	}
}

func TestLaunchArgsShadedDriver(t *testing.T) {
	makeJar := func(entries map[string]string) string {
		t.Helper()
		dir := t.TempDir()
		f, err := os.Create(filepath.Join(dir, "app.jar"))
		if err != nil {
			t.Fatal(err)
		}
		w := zip.NewWriter(f)
		for k, v := range entries {
			z, err := w.Create(k)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = z.Write([]byte(v)); err != nil {
				t.Fatal(err)
			}
		}
		if err = w.Close(); err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	shaded := makeJar(map[string]string{
		"META-INF/MANIFEST.MF":      "Main-Class: demo.Main\r\n",
		"org/postgresql/Driver.class": "stub",
	})
	i := instance{cfg: Config{Bundle: shaded}, dir: t.TempDir(), web: 8080, project: detect.Project{DBKind: "postgresql", Adapt: &detect.Plan{}}}
	args, err := i.launchArgs()
	if err != nil || !slices.Contains(args, "-jar") {
		t.Fatalf("expected -jar for shaded driver uber-jar, got args=%v err=%v", args, err)
	}

	plain := makeJar(map[string]string{
		"META-INF/MANIFEST.MF": "Main-Class: demo.Main\r\n",
	})
	i2 := instance{cfg: Config{Bundle: plain}, dir: t.TempDir(), web: 8080, project: detect.Project{DBKind: "postgresql", Adapt: &detect.Plan{}}}
	args2, err := i2.launchArgs()
	if err != nil || !slices.Contains(args2, "-cp") {
		t.Fatalf("expected -cp with bundled JDBC driver when jar lacks driver, got args=%v err=%v", args2, err)
	}
}

func TestStopPGDoesNotHangOnPgCtlFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX sleep fixture")
	}
	portable := t.TempDir()
	binDir := filepath.Join(portable, "pg17", "bin")
	if err := os.MkdirAll(binDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "pg_ctl"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("P2A_PORTABLE", portable)
	cmd := exec.Command("/bin/sleep", "30")
	proc, err := start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	i := instance{dir: t.TempDir()}
	startTime := time.Now()
	err = i.stopPG(proc)
	elapsed := time.Since(startTime)
	if err == nil {
		t.Fatal("expected stopPG error when pg_ctl fails")
	}
	if elapsed > 12*time.Second {
		t.Fatalf("stopPG hung for %v instead of failing fast", elapsed)
	}
}

func TestMySQLSocketPrefersPrivateTempDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket only")
	}
	longDir := filepath.Join(t.TempDir(), strings.Repeat("a", 110))
	i := instance{dir: longDir, secret: "0123456789abcdef0123456789abcdef"}
	sock := i.dbSocket()
	if len(sock) >= 102 {
		t.Fatalf("socket path too long: %d (%s)", len(sock), sock)
	}
	if len(filepath.Join(os.TempDir(), "p2a-0123456789abcdef.sock")) < 102 && !strings.HasPrefix(sock, filepath.Clean(os.TempDir())) {
		t.Fatalf("expected socket in private TempDir %q, got %q", os.TempDir(), sock)
	}
}
