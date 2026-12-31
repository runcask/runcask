package runtimefetch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPrepareBackupCorruptWithLocalFixture(t *testing.T) {
	realJRE := filepath.Join("..", "..", "Windows-C2C", "deps", "jre.zip")
	if _, err := os.Stat(realJRE); err != nil {
		t.Skip("requires local Windows-C2C/deps/jre.zip")
	}
	absJRE, err := filepath.Abs(realJRE)
	if err != nil {
		t.Fatal(err)
	}
	downloads := t.TempDir()
	if err := os.Symlink(absJRE, filepath.Join(downloads, "jre.zip")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("P2A_DOWNLOADS", downloads)

	base := t.TempDir()
	depsDir := filepath.Join(base, "Windows-C2C", "deps")
	if err := os.MkdirAll(depsDir, 0700); err != nil {
		t.Fatal(err)
	}
	corrupt := filepath.Join(depsDir, "jre.zip")
	if err := os.WriteFile(corrupt, []byte("corrupted"), 0600); err != nil {
		t.Fatal(err)
	}

	// 1. Default BackupCorrupt=false must refuse and leave original file intact!
	if err := Prepare(t.Context(), base, "jre.zip", Options{DepsDir: depsDir, BackupCorrupt: false}); err == nil {
		t.Fatal("Prepare overwrote corrupt jre.zip without BackupCorrupt")
	}
	if b, err := os.ReadFile(corrupt); err != nil || string(b) != "corrupted" {
		t.Fatalf("corrupt jre.zip altered: %q %v", b, err)
	}

	// 2. BackupCorrupt=true must verify download, back up old file, and link valid archive!
	if err := Prepare(t.Context(), base, "jre.zip", Options{DepsDir: depsDir, BackupCorrupt: true}); err != nil {
		t.Fatalf("Prepare with BackupCorrupt failed: %v", err)
	}
	baks, _ := filepath.Glob(filepath.Join(depsDir, "jre.zip.corrupt-*"))
	if len(baks) != 1 {
		t.Fatalf("expected 1 backup file, got %v", baks)
	}
	if b, err := os.ReadFile(baks[0]); err != nil || string(b) != "corrupted" {
		t.Fatalf("backup content mismatch: %q %v", b, err)
	}
	if !hasValidFile(corrupt, findSpec(winDepSpecs, "jre.zip").SHA256) {
		t.Fatal("repaired jre.zip failed SHA-256 verification")
	}

	// 3. Re-running on already valid archive is a no-op!
	if err := Prepare(t.Context(), base, "jre.zip", Options{DepsDir: depsDir, BackupCorrupt: false}); err != nil {
		t.Fatalf("idempotent Prepare failed: %v", err)
	}
}

func TestPrepareRejectsTamperedDownloadWithoutTouchingExisting(t *testing.T) {
	downloads := t.TempDir()
	if err := os.WriteFile(filepath.Join(downloads, "jre.zip"), []byte("bad-mirror-payload"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("P2A_DOWNLOADS", downloads)

	base := t.TempDir()
	depsDir := filepath.Join(base, "Windows-C2C", "deps")
	if err := os.MkdirAll(depsDir, 0700); err != nil {
		t.Fatal(err)
	}
	orig := filepath.Join(depsDir, "jre.zip")
	if err := os.WriteFile(orig, []byte("keep-original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Prepare(t.Context(), base, "jre.zip", Options{DepsDir: depsDir, BackupCorrupt: true}); err == nil {
		t.Fatal("accepted tampered download")
	}
	if b, err := os.ReadFile(orig); err != nil || string(b) != "keep-original" {
		t.Fatalf("original file touched despite failed download verification: %q %v", b, err)
	}
}

func TestUnpackedMySQLZeroByteAndGarnetMissingDLLRepair(t *testing.T) {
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

	// 1. Unpack Windows MySQL preview runtime cleanly.
	if err := EnsureWinMySQLPreview(t.Context(), absDeps, portable, Options{DepsDir: absDeps, PortableDir: portable}); err != nil {
		t.Fatalf("initial EnsureWinMySQLPreview failed: %v", err)
	}
	if err := VerifyUnpackedForOS(t.Context(), "win-mysql-preview", portable, "windows"); err != nil {
		t.Fatalf("VerifyUnpackedForOS failed on clean mysql84: %v", err)
	}

	// Codex reproducer A: truncate mysqld.exe to 0 bytes -> MUST fail verification & repair!
	mysqld := filepath.Join(portable, "mysql84", "bin", "mysqld.exe")
	if err := os.Truncate(mysqld, 0); err != nil {
		t.Fatal(err)
	}
	if err := VerifyUnpackedForOS(t.Context(), "win-mysql-preview", portable, "windows"); err == nil || errors.Is(err, ErrNotInstalled) {
		t.Fatalf("expected corrupt error for 0-byte mysqld.exe, got %v", err)
	}
	if err := EnsureWinMySQLPreview(t.Context(), absDeps, portable, Options{DepsDir: absDeps, PortableDir: portable, BackupCorrupt: false}); err == nil {
		t.Fatal("EnsureWinMySQLPreview succeeded on 0-byte mysqld.exe without BackupCorrupt")
	}
	if err := EnsureWinMySQLPreview(t.Context(), absDeps, portable, Options{DepsDir: absDeps, PortableDir: portable, BackupCorrupt: true}); err != nil {
		t.Fatalf("EnsureWinMySQLPreview repair failed: %v", err)
	}
	st, err := os.Stat(mysqld)
	if err != nil || st.Size() == 0 {
		t.Fatalf("repaired mysqld.exe still missing or 0 bytes: st=%v err=%v", st, err)
	}
	if err := VerifyUnpackedForOS(t.Context(), "win-mysql-preview", portable, "windows"); err != nil {
		t.Fatalf("VerifyUnpackedForOS failed after mysql repair: %v", err)
	}

	// 2. Unpack Windows Garnet + .NET preview runtime cleanly.
	if err := EnsureWinCachePreview(t.Context(), absDeps, portable, Options{DepsDir: absDeps, PortableDir: portable}); err != nil {
		t.Fatalf("initial EnsureWinCachePreview failed: %v", err)
	}
	if err := VerifyUnpackedForOS(t.Context(), "win-cache-preview", portable, "windows"); err != nil {
		t.Fatalf("VerifyUnpackedForOS failed on clean cache preview: %v", err)
	}

	// Codex reproducer B: delete Garnet's lua54.dll -> MUST fail verification & repair!
	luaDLL := filepath.Join(portable, "garnet", "lua54.dll")
	if err := os.Remove(luaDLL); err != nil {
		t.Fatal(err)
	}
	err = VerifyUnpackedForOS(t.Context(), "win-cache-preview", portable, "windows")
	if err == nil || errors.Is(err, ErrNotInstalled) || !strings.Contains(err.Error(), "lua54.dll") {
		t.Fatalf("expected corrupt error naming lua54.dll, got %v", err)
	}
	if err := EnsureWinCachePreview(t.Context(), absDeps, portable, Options{DepsDir: absDeps, PortableDir: portable, BackupCorrupt: false}); err == nil {
		t.Fatal("EnsureWinCachePreview succeeded with missing lua54.dll without BackupCorrupt")
	}
	if err := EnsureWinCachePreview(t.Context(), absDeps, portable, Options{DepsDir: absDeps, PortableDir: portable, BackupCorrupt: true}); err != nil {
		t.Fatalf("EnsureWinCachePreview repair failed: %v", err)
	}
	if st, err := os.Stat(luaDLL); err != nil || st.Size() == 0 {
		t.Fatalf("repaired lua54.dll missing or empty: st=%v err=%v", st, err)
	}
	if err := VerifyUnpackedForOS(t.Context(), "win-cache-preview", portable, "windows"); err != nil {
		t.Fatalf("VerifyUnpackedForOS failed after garnet repair: %v", err)
	}

	// 3. Same-length in-place byte corruption of a non-entrypoint DLL must ALSO be caught!
	rawDLL, err := os.ReadFile(luaDLL)
	if err != nil || len(rawDLL) < 16 {
		t.Fatal(err)
	}
	rawDLL[0] ^= 0xff
	if err := os.WriteFile(luaDLL, rawDLL, 0600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyUnpackedForOS(t.Context(), "win-cache-preview", portable, "windows"); err == nil || errors.Is(err, ErrNotInstalled) {
		t.Fatalf("expected hash mismatch error for tampered lua54.dll, got %v", err)
	}
}

func TestDownloadProgressFormattingAndThrottling(t *testing.T) {
	known := formatDownloadProgress("mysql.zip", 50<<20, 150<<20, 5*time.Second)
	if !strings.Contains(known, "mysql.zip") || !strings.Contains(known, "50.0 / 150.0 MiB") || !strings.Contains(known, "33%") || !strings.Contains(known, "10.0 MiB/s") {
		t.Fatalf("unexpected known-size progress format: %q", known)
	}
	unknown := formatDownloadProgress("jre.zip", 12<<20, -1, 2*time.Second)
	if !strings.Contains(unknown, "12.0 MiB") || !strings.Contains(unknown, "6.0 MiB/s") {
		t.Fatalf("unexpected unknown-size progress format: %q", unknown)
	}
	var msgs []string
	tr := newProgressTracker("test.zip", 10<<20, func(s string) { msgs = append(msgs, s) })
	tr.minPeriod = time.Hour
	_, _ = tr.Write(make([]byte, 1<<20))
	_, _ = tr.Write(make([]byte, 1<<20))
	if len(msgs) != 0 {
		t.Fatalf("expected throttled progress before minPeriod, got %v", msgs)
	}
	tr.Finish()
	if len(msgs) != 1 || !strings.Contains(msgs[0], "2.0 / 10.0 MiB") {
		t.Fatalf("expected final progress emission, got %v", msgs)
	}
}

func TestPublishRuntimeRollback(t *testing.T) {
	for _, dir := range []bool{false, true} {
		root := t.TempDir()
		dest := filepath.Join(root, "runtime")
		file := dest
		if dir {
			if err := os.Mkdir(dest, 0700); err != nil {
				t.Fatal(err)
			}
			file = filepath.Join(dest, "data")
		}
		if err := os.WriteFile(file, []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
		stage := filepath.Join(root, "missing")
		if err := publishPrepared(t.Context(), stage, dest, true, Options{BackupCorrupt: true}); err == nil {
			t.Fatal("failed rename succeeded")
		}
		if b, err := os.ReadFile(file); err != nil || string(b) != "original" {
			t.Fatalf("previous installation missing: %v", err)
		}
		if err := os.WriteFile(stage, []byte("replacement"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := publishPrepared(t.Context(), stage, dest, false, Options{}); err == nil {
			t.Fatal("silently replaced an unexpected installation")
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := publishPrepared(ctx, stage, dest, true, Options{BackupCorrupt: true}); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(file); err != nil || string(b) != "original" {
			t.Fatalf("lost previous installation: %v", err)
		}
		if matches, _ := filepath.Glob(dest + ".corrupt-*"); len(matches) > 0 {
			t.Fatalf("unexpected backups %v", matches)
		}
	}
}

func TestMacRuntimeValidation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX file modes")
	}
	for _, tc := range []struct {
		item, sub, sha string
		files          []string
	}{
		{"gradle", gradle8Spec.Name, gradle8Spec.SHA256, []string{"bin/gradle", "lib/gradle-launcher-8.14.3.jar"}},
		{"gradle9", gradle9Spec.Name, gradle9Spec.SHA256, []string{"bin/gradle", "lib/gradle-launcher-9.2.1.jar"}},
		{"postgresql", "pg17", macPostgresSpec().SHA256, []string{"bin/postgres", "bin/initdb", "bin/pg_ctl", "share/postgresql/postgres.bki"}},
	} {
		t.Run(tc.item, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, tc.sub)
			verify := func() error { return VerifyUnpackedForOS(t.Context(), tc.item, root, "darwin") }
			if err := verify(); !errors.Is(err, ErrNotInstalled) {
				t.Fatal(err)
			}
			for _, name := range tc.files {
				dest := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dest, []byte("valid"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := verify(); err == nil {
				t.Fatal("missing version marker accepted")
			}
			if err := os.WriteFile(filepath.Join(dir, ".verified"), []byte(tc.sha+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := verify(); err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(dir, tc.files[0])
			if err := os.Chmod(bin, 0600); err != nil {
				t.Fatal(err)
			}
			if err := verify(); err == nil {
				t.Fatal("non-executable command accepted")
			}
			if err := os.Chmod(bin, 0700); err != nil {
				t.Fatal(err)
			}
			entries, err := collectDirManifest(t.Context(), dir)
			if err != nil {
				t.Fatal(err)
			}
			if err := writeDirVerification(dir, tc.sha, entries); err != nil {
				t.Fatal(err)
			}
			if err := verify(); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, tc.files[len(tc.files)-1]), []byte("stale"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := verify(); err == nil {
				t.Fatal("same-size corruption accepted")
			}
		})
	}
}
