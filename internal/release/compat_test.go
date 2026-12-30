package release

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runcask/internal/build"
	"runcask/internal/detect"
	"strings"
	"testing"
)

// minimalAMD64PE builds a minimal valid PE32+ (AMD64) header accepted by debug/pe.
func minimalAMD64PE() []byte {
	buf := make([]byte, 0x100)
	buf[0], buf[1] = 'M', 'Z'
	binary.LittleEndian.PutUint32(buf[0x3c:0x40], 0x80)
	copy(buf[0x80:0x84], []byte{'P', 'E', 0, 0})
	binary.LittleEndian.PutUint16(buf[0x84:0x86], 0x8664) // IMAGE_FILE_MACHINE_AMD64
	return buf
}

func minimalValidJar(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	mf, err := zw.Create("META-INF/MANIFEST.MF")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = mf.Write([]byte("Manifest-Version: 1.0\nMain-Class: App\n"))
	cls, err := zw.Create("App.class")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = cls.Write([]byte{0xca, 0xfe, 0xba, 0xbe, 0, 0, 0, 61})
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeSyntheticInstaller(t *testing.T, dest string, p Product, launchers []string, extras map[string][]byte) {
	t.Helper()
	f, err := os.Create(dest)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	meta, err := w.Create("product.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(meta).Encode(p); err != nil {
		t.Fatal(err)
	}
	peBytes := minimalAMD64PE()
	for _, l := range launchers {
		lw, err := w.Create(l)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := lw.Write(peBytes); err != nil {
			t.Fatal(err)
		}
	}
	jar := minimalValidJar(t)
	jarSum := fmt.Sprintf("%x", sha256.Sum256(jar))
	rep := build.Report{
		Project: detect.Project{
			Version: detect.Version,
			Name:    "nodb-app",
			Adapt: &detect.Plan{
				Framework: "http",
				Tool:      "jar",
				Jar:       "app.jar",
				Entry:     "/",
				Runtime:   17,
			},
		},
		Files: []build.Entry{{Path: "app.jar", SHA256: jarSum, Bytes: int64(len(jar))}},
	}
	repBytes, _ := json.Marshal(rep)
	mw, _ := w.Create("app/manifest.json")
	_, _ = mw.Write(repBytes)
	jw, _ := w.Create("app/app.jar")
	_, _ = jw.Write(jar)
	for k, v := range extras {
		ew, err := w.Create(k)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ew.Write(v); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestExpandLauncherFormatCompatibility(t *testing.T) {
	dir := t.TempDir()
	baseProd := Product{ID: "p-0123456789abcdef", Title: "Demo", Version: "1.5.3"}

	// Note: without deps/jre.zip, Expand validates archive entries, product.json, launcher PE,
	// app bundle, audit, and settings before failing at UnpackContext ("jre.zip").
	checkUnpackReachesDeps := func(t *testing.T, name string, p Product, launchers []string, extras map[string][]byte, wantErrSub string) {
		t.Helper()
		src := filepath.Join(dir, name+".exe")
		writeSyntheticInstaller(t, src, p, launchers, extras)
		out := filepath.Join(dir, "out-"+name)
		if err := os.MkdirAll(out, 0700); err != nil {
			t.Fatal(err)
		}
		err := Expand(src, out)
		if wantErrSub == "" {
			// Should pass launcher & app checks and only fail at missing deps/jre.zip.
			if err == nil || !strings.Contains(err.Error(), "jre.zip") {
				t.Fatalf("%s: expected expansion to pass launcher validation and reach deps/jre.zip, got: %v", name, err)
			}
			got, lerr := InstalledLauncher(out)
			if lerr != nil || filepath.Base(got) != launchers[0] {
				t.Fatalf("%s: InstalledLauncher = %q, %v", name, got, lerr)
			}
			return
		}
		if err == nil || !strings.Contains(err.Error(), wantErrSub) {
			t.Fatalf("%s: expected error containing %q, got: %v", name, wantErrSub, err)
		}
	}

	// 1. Legacy Project2App (Format 0 + Project2App.exe) -> accepted
	checkUnpackReachesDeps(t, "legacy-v0", baseProd, []string{LauncherLegacy}, nil, "")
	// 2. Explicit Legacy Format 1 + Project2App.exe -> accepted
	p1 := baseProd
	p1.Format = PackageFormatLegacy
	checkUnpackReachesDeps(t, "legacy-v1", p1, []string{LauncherLegacy}, nil, "")
	// 3. Runcask 1.5.4 (Format 0 + Runcask.exe) -> accepted
	checkUnpackReachesDeps(t, "runcask-154", baseProd, []string{LauncherCurrent}, nil, "")
	// 4. Current Runcask (Format 2 + Runcask.exe) -> accepted
	p2 := baseProd
	p2.Format = PackageFormatCurrent
	checkUnpackReachesDeps(t, "runcask-v2", p2, []string{LauncherCurrent}, nil, "")

	// 5. Reject dual launchers
	checkUnpackReachesDeps(t, "dual-launchers", baseProd, []string{LauncherLegacy, LauncherCurrent}, nil, "多个启动器")
	// 6. Reject missing launcher
	checkUnpackReachesDeps(t, "no-launcher", baseProd, nil, nil, "缺少启动器")
	// 7. Reject format/launcher mismatch
	checkUnpackReachesDeps(t, "mismatch-v2", p2, []string{LauncherLegacy}, nil, "不匹配")
	checkUnpackReachesDeps(t, "mismatch-v1", p1, []string{LauncherCurrent}, nil, "不匹配")
	// 8. Reject unknown extra file
	checkUnpackReachesDeps(t, "unknown-file", p2, []string{LauncherCurrent}, map[string][]byte{"evil.exe": minimalAMD64PE()}, "未知文件")
	// 9. Reject unknown format version
	pBad := baseProd
	pBad.Format = 99
	checkUnpackReachesDeps(t, "bad-format", pBad, []string{LauncherCurrent}, nil, "格式版本")
}

func TestInspectRootsAndConflictGuard(t *testing.T) {
	base := t.TempDir()
	p := Product{ID: "p-0123456789abcdef", Title: "Demo", Version: "1.5.5"}
	newRoot := filepath.Join(base, "Runcask", p.ID)
	legacyRoot := filepath.Join(base, "Project2App", p.ID)

	// 1. Fresh install: neither exists
	plan, err := InspectRoots(newRoot, legacyRoot, p)
	if err != nil || plan.NeedsMigration || plan.NewInstalled || plan.LegacyInstalled {
		t.Fatalf("unexpected fresh plan: %+v err=%v", plan, err)
	}

	// 2. Legacy data + program exists, newRoot absent -> NeedsMigration
	if err := os.MkdirAll(filepath.Join(legacyRoot, "program"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(legacyRoot, "current", "data"), 0700); err != nil {
		t.Fatal(err)
	}
	legacyProd := p
	legacyProd.Version = "1.5.3"
	raw, _ := json.Marshal(legacyProd)
	if err := os.WriteFile(filepath.Join(legacyRoot, "program", "product.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	plan, err = InspectRoots(newRoot, legacyRoot, p)
	if err != nil || !plan.NeedsMigration || !plan.LegacyInstalled || !plan.LegacyHasData || plan.Previous.Version != "1.5.3" {
		t.Fatalf("expected migration plan, got %+v err=%v", plan, err)
	}

	// 3. Wrong product ID in legacy program -> rejected
	wrong := p
	wrong.ID = "p-fedcba9876543210"
	if _, err := InspectRoots(newRoot, legacyRoot, wrong); err == nil {
		t.Fatal("accepted mismatched legacy product ID")
	}

	// 4. Both legacyRoot and newRoot have data -> FORBIDDEN automatic overwrite!
	if err := os.MkdirAll(filepath.Join(newRoot, "current", "data"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectRoots(newRoot, legacyRoot, p); err == nil || !strings.Contains(err.Error(), "同时存在") {
		t.Fatalf("expected dual-root conflict error, got: %v", err)
	}

	// 5. After migration receipt + legacy current/program archived, newRoot upgrades cleanly without false conflict
	if err := os.RemoveAll(filepath.Join(legacyRoot, "program")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(legacyRoot, "current"), filepath.Join(legacyRoot, "migrated-current-20261229-120000")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyRoot, migrationReceipt), []byte(`{"target":"`+newRoot+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	plan, err = InspectRoots(newRoot, legacyRoot, p)
	if err != nil || plan.NeedsMigration || !plan.NewHasData {
		t.Fatalf("expected completed migration to allow normal newRoot flow, got %+v err=%v", plan, err)
	}
}

func TestInstallWithMigrationEndToEnd(t *testing.T) {
	depsDir := filepath.Join("..", "..", "Windows-C2C", "deps")
	if _, err := os.Stat(filepath.Join(depsDir, "jre.zip")); err != nil {
		t.Skip("requires local Windows-C2C/deps/jre.zip")
	}
	jreBytes, err := os.ReadFile(filepath.Join(depsDir, "jre.zip"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("P2A_STATE_KEY_DIR", filepath.Join(t.TempDir(), "keys"))

	base := t.TempDir()
	p := Product{ID: "p-0123456789abcdef", Title: "Demo", Version: "1.5.5", Format: PackageFormatCurrent}
	newRoot := filepath.Join(base, "Runcask", p.ID)
	legacyRoot := filepath.Join(base, "Project2App", p.ID)

	// Build a valid legacy Project2App installer (Project2App.exe + Format 0) and install it into legacyRoot.
	oldProd := Product{ID: p.ID, Title: p.Title, Version: "1.5.3"}
	oldExe := filepath.Join(base, "Old-1.5.3.exe")
	writeSyntheticInstaller(t, oldExe, oldProd, []string{LauncherLegacy}, map[string][]byte{"deps/jre.zip": jreBytes})
	if err := Install(oldExe, legacyRoot); err != nil {
		t.Fatalf("failed to install legacy v1 exe: %v", err)
	}
	gotOldLauncher, err := InstalledLauncher(filepath.Join(legacyRoot, "program"))
	if err != nil || filepath.Base(gotOldLauncher) != LauncherLegacy {
		t.Fatalf("expected legacy launcher Project2App.exe, got %q %v", gotOldLauncher, err)
	}

	// Seed legacy current/ with a legacy v1.4 JSON state.bin using "-- project2app no database\n" and user data!
	legacyNoDBHash := fmt.Sprintf("nodb-%x", sha256.Sum256([]byte("-- project2app no database\n")))
	if err := os.MkdirAll(filepath.Join(legacyRoot, "current", "data"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(legacyRoot, "current", "uploads"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyRoot, "current", "uploads", "photo.txt"), []byte("user-photo"), 0600); err != nil {
		t.Fatal(err)
	}
	stateJSON, _ := json.Marshal(struct{ Master, App, Schema string }{
		Master: strings.Repeat("a", 64),
		App:    strings.Repeat("b", 64),
		Schema: legacyNoDBHash,
	})
	if err := os.WriteFile(filepath.Join(legacyRoot, "current", "state.bin"), stateJSON, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(legacyRoot, "studio", "updates"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyRoot, "studio", "updates", "source.json"), []byte(`{"Feed":"https://example.invalid/feed.json"}`), 0600); err != nil {
		t.Fatal(err)
	}

	// Build new Runcask 1.5.5 installer and migrate!
	newExe := filepath.Join(base, "New-1.5.5.exe")
	writeSyntheticInstaller(t, newExe, p, []string{LauncherCurrent}, map[string][]byte{"deps/jre.zip": jreBytes})
	if err := InstallWithMigration(newExe, newRoot, legacyRoot); err != nil {
		t.Fatalf("InstallWithMigration failed: %v", err)
	}

	// Verify newRoot has Runcask.exe, migrated data, pre-migration backup, and update config.
	gotNewLauncher, err := InstalledLauncher(filepath.Join(newRoot, "program"))
	if err != nil || filepath.Base(gotNewLauncher) != LauncherCurrent {
		t.Fatalf("expected Runcask.exe in newRoot, got %q %v", gotNewLauncher, err)
	}
	if raw, err := os.ReadFile(filepath.Join(newRoot, "current", "uploads", "photo.txt")); err != nil || string(raw) != "user-photo" {
		t.Fatalf("migrated upload missing: %q %v", raw, err)
	}
	if raw, err := os.ReadFile(filepath.Join(newRoot, "studio", "updates", "source.json")); err != nil || !strings.Contains(string(raw), "example.invalid") {
		t.Fatalf("migrated update source missing: %q %v", raw, err)
	}
	if backups, err := os.ReadDir(filepath.Join(newRoot, "backups")); err != nil || len(backups) == 0 {
		t.Fatalf("expected pre-migration backup in newRoot/backups, got %v %v", backups, err)
	}

	// Verify legacyRoot archived cleanly and subsequent upgrade works without false conflict.
	if _, err := os.Stat(filepath.Join(legacyRoot, "program")); !os.IsNotExist(err) {
		t.Fatalf("verified legacy program should be removed after migration to prevent split-brain")
	}
	if _, err := os.Stat(filepath.Join(legacyRoot, migrationReceipt)); err != nil {
		t.Fatalf("missing migration receipt in legacyRoot: %v", err)
	}
	planAfter, err := InspectRoots(newRoot, legacyRoot, p)
	if err != nil || planAfter.NeedsMigration || !planAfter.NewInstalled {
		t.Fatalf("post-migration InspectRoots failed: %+v err=%v", planAfter, err)
	}
	// Follow-up upgrade on newRoot should succeed cleanly.
	pNext := p
	pNext.Version = "1.5.6"
	nextExe := filepath.Join(base, "New-1.5.6.exe")
	writeSyntheticInstaller(t, nextExe, pNext, []string{LauncherCurrent}, map[string][]byte{"deps/jre.zip": jreBytes})
	if err := InstallWithMigration(nextExe, newRoot, legacyRoot); err != nil {
		t.Fatalf("follow-up upgrade after migration failed: %v", err)
	}
	gotProd, err := InstalledProduct(filepath.Join(newRoot, "program"))
	if err != nil || gotProd.Version != "1.5.6" {
		t.Fatalf("expected version 1.5.6 after follow-up upgrade, got %+v err=%v", gotProd, err)
	}
}

func TestInstallWithMigrationRecoveryEdgeCases(t *testing.T) {
	depsDir := filepath.Join("..", "..", "Windows-C2C", "deps")
	if _, err := os.Stat(filepath.Join(depsDir, "jre.zip")); err != nil {
		t.Skip("requires local Windows-C2C/deps/jre.zip")
	}
	jreBytes, err := os.ReadFile(filepath.Join(depsDir, "jre.zip"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("P2A_STATE_KEY_DIR", filepath.Join(t.TempDir(), "keys"))

	setupLegacy := func(t *testing.T, base string, p Product) (string, string, string) {
		t.Helper()
		newRoot := filepath.Join(base, "Runcask", p.ID)
		legacyRoot := filepath.Join(base, "Project2App", p.ID)
		oldProd := Product{ID: p.ID, Title: p.Title, Version: "1.5.3"}
		oldExe := filepath.Join(base, "Old-1.5.3.exe")
		writeSyntheticInstaller(t, oldExe, oldProd, []string{LauncherLegacy}, map[string][]byte{"deps/jre.zip": jreBytes})
		if err := Install(oldExe, legacyRoot); err != nil {
			t.Fatal(err)
		}
		legacyNoDBHash := fmt.Sprintf("nodb-%x", sha256.Sum256([]byte("-- project2app no database\n")))
		if err := os.MkdirAll(filepath.Join(legacyRoot, "current", "data"), 0700); err != nil {
			t.Fatal(err)
		}
		stateJSON, _ := json.Marshal(struct{ Master, App, Schema string }{
			Master: strings.Repeat("a", 64),
			App:    strings.Repeat("b", 64),
			Schema: legacyNoDBHash,
		})
		if err := os.WriteFile(filepath.Join(legacyRoot, "current", "state.bin"), stateJSON, 0600); err != nil {
			t.Fatal(err)
		}
		newExe := filepath.Join(base, "New-1.5.5.exe")
		writeSyntheticInstaller(t, newExe, p, []string{LauncherCurrent}, map[string][]byte{"deps/jre.zip": jreBytes})
		return newRoot, legacyRoot, newExe
	}

	p := Product{ID: "p-0123456789abcdef", Title: "Demo", Version: "1.5.5", Format: PackageFormatCurrent}

	// Case 1: Legacy root has leftover previous-* directory alongside current/ -> must archive it so next upgrade is NOT blocked!
	t.Run("legacy_leftover_previous_dir", func(t *testing.T) {
		base := t.TempDir()
		newRoot, legacyRoot, newExe := setupLegacy(t, base, p)
		prevDir := filepath.Join(legacyRoot, "previous-20261228-120000.000000000")
		if err := os.MkdirAll(prevDir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(prevDir, "keep.txt"), []byte("archived"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := InstallWithMigration(newExe, newRoot, legacyRoot); err != nil {
			t.Fatalf("migration failed with leftover previous-* dir: %v", err)
		}
		if _, err := os.Stat(prevDir); !os.IsNotExist(err) {
			t.Fatal("leftover previous-* dir was not archived")
		}
		archived, _ := filepath.Glob(filepath.Join(legacyRoot, "migrated-previous-*", "keep.txt"))
		if len(archived) != 1 {
			t.Fatalf("expected archived previous-* copy preserved, got %v", archived)
		}
		// Follow-up upgrade MUST succeed cleanly!
		pNext := p
		pNext.Version = "1.5.6"
		nextExe := filepath.Join(base, "New-1.5.6.exe")
		writeSyntheticInstaller(t, nextExe, pNext, []string{LauncherCurrent}, map[string][]byte{"deps/jre.zip": jreBytes})
		if err := InstallWithMigration(nextExe, newRoot, legacyRoot); err != nil {
			t.Fatalf("follow-up upgrade blocked after previous-* migration: %v", err)
		}
	})

	// Case 2: newRoot pre-exists containing ONLY benign instance.lock and studio/instance.lock -> migration MUST succeed!
	t.Run("new_root_benign_lock_only", func(t *testing.T) {
		base := t.TempDir()
		newRoot, legacyRoot, newExe := setupLegacy(t, base, p)
		if err := os.MkdirAll(filepath.Join(newRoot, "studio"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(newRoot, "instance.lock"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(newRoot, "studio", "instance.lock"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := InstallWithMigration(newExe, newRoot, legacyRoot); err != nil {
			t.Fatalf("migration failed when newRoot had only benign instance.lock files: %v", err)
		}
		if _, err := InstalledProduct(filepath.Join(newRoot, "program")); err != nil {
			t.Fatalf("newRoot program missing after lock-only migration: %v", err)
		}
	})

	// Case 3: newRoot contains an unknown user file -> must NOT be removed or overwritten!
	t.Run("new_root_unknown_file_protected", func(t *testing.T) {
		base := t.TempDir()
		newRoot, legacyRoot, newExe := setupLegacy(t, base, p)
		if err := os.MkdirAll(newRoot, 0700); err != nil {
			t.Fatal(err)
		}
		userFile := filepath.Join(newRoot, "user-note.txt")
		if err := os.WriteFile(userFile, []byte("precious"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := InstallWithMigration(newExe, newRoot, legacyRoot); err == nil {
			t.Fatal("migration overwrote non-empty newRoot containing user file")
		}
		if raw, err := os.ReadFile(userFile); err != nil || string(raw) != "precious" {
			t.Fatalf("user file in newRoot was damaged: %q %v", raw, err)
		}
	})

	// Case 4: Crash AFTER newRoot committed and BEFORE legacyRoot archival completed -> retry MUST resume cleanly,
	// while diverged data in either root MUST still be blocked!
	t.Run("interrupted_post_commit_archive_resumes", func(t *testing.T) {
		base := t.TempDir()
		newRoot, legacyRoot, newExe := setupLegacy(t, base, p)
		// Run a full migration, then simulate a crash right before step 6 (restore legacy live state + provenance).
		if err := InstallWithMigration(newExe, newRoot, legacyRoot); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(legacyRoot, migrationReceipt)); err != nil {
			t.Fatal(err)
		}
		movedCur, _ := filepath.Glob(filepath.Join(legacyRoot, "migrated-current-*"))
		if len(movedCur) != 1 {
			t.Fatalf("expected 1 archived current, got %v", movedCur)
		}
		if err := os.Rename(movedCur[0], filepath.Join(legacyRoot, "current")); err != nil {
			t.Fatal(err)
		}
		curDigest, err := hashMigrationTree(filepath.Join(newRoot, "current"), nil)
		if err != nil {
			t.Fatal(err)
		}
		bakDigest, err := hashMigrationTree(filepath.Join(newRoot, "backups"), nil)
		if err != nil {
			t.Fatal(err)
		}
		prov, _ := json.Marshal(migrationMeta{
			LegacyRoot:    filepath.Clean(legacyRoot),
			ProductID:     p.ID,
			CurrentDigest: curDigest,
			BackupsDigest: bakDigest,
			MigratedAt:    "2026-12-29T17:00:00Z",
		})
		if err := os.WriteFile(filepath.Join(newRoot, migrationProvenance), prov, 0600); err != nil {
			t.Fatal(err)
		}

		// InspectRoots must recognize resumable interrupted archival!
		plan, err := InspectRoots(newRoot, legacyRoot, p)
		if err != nil || !plan.ResumeArchive || !plan.NewInstalled {
			t.Fatalf("expected ResumeArchive=true on identical interrupted roots, got %+v err=%v", plan, err)
		}

		// If legacyRoot diverged after crash, InspectRoots MUST reject with dual-root conflict!
		divergeFile := filepath.Join(legacyRoot, "current", "diverged.txt")
		if err := os.WriteFile(divergeFile, []byte("new-write"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := InspectRoots(newRoot, legacyRoot, p); err == nil {
			t.Fatal("accepted diverged dual roots as resumable migration")
		}
		if err := os.Remove(divergeFile); err != nil {
			t.Fatal(err)
		}

		// Retry InstallWithMigration must finish archiving legacyRoot and succeed!
		if err := InstallWithMigration(newExe, newRoot, legacyRoot); err != nil {
			t.Fatalf("retry InstallWithMigration failed after interrupted archival: %v", err)
		}
		if _, err := os.Stat(filepath.Join(legacyRoot, migrationReceipt)); err != nil {
			t.Fatalf("missing migration receipt after resume: %v", err)
		}
		if _, err := os.Stat(filepath.Join(newRoot, migrationProvenance)); !os.IsNotExist(err) {
			t.Fatal("provenance file was not cleaned up after completed archival")
		}
	})

	// Case 5 (Codex v1.5.5 reproducers): Crash AFTER legacyRoot/current was ALREADY archived
	// to migrated-current-*, leaving migrationProvenance in newRoot.
	// If newRoot/current disappears OR an uploaded file inside newRoot/current changes,
	// recovery MUST STOP and report available archived data/backups instead of reporting success!
	t.Run("interrupted_after_legacy_current_archived_rejects_missing_or_modified_new_current", func(t *testing.T) {
		base := t.TempDir()
		newRoot, legacyRoot, newExe := setupLegacy(t, base, p)
		uploadFile := filepath.Join(legacyRoot, "current", "uploads", "avatar.txt")
		if err := os.MkdirAll(filepath.Dir(uploadFile), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(uploadFile, []byte("original-upload"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := InstallWithMigration(newExe, newRoot, legacyRoot); err != nil {
			t.Fatal(err)
		}
		// Simulate crash AFTER legacyRoot/current -> migrated-current-* happened,
		// BEFORE .migrated-to-runcask was written and BEFORE .migrated-from-project2app was removed.
		if err := os.Remove(filepath.Join(legacyRoot, migrationReceipt)); err != nil {
			t.Fatal(err)
		}
		curDigest, err := hashMigrationTree(filepath.Join(newRoot, "current"), nil)
		if err != nil {
			t.Fatal(err)
		}
		bakDigest, err := hashMigrationTree(filepath.Join(newRoot, "backups"), nil)
		if err != nil {
			t.Fatal(err)
		}
		prov, _ := json.Marshal(migrationMeta{
			LegacyRoot:    filepath.Clean(legacyRoot),
			ProductID:     p.ID,
			CurrentDigest: curDigest,
			BackupsDigest: bakDigest,
			MigratedAt:    "2026-12-30T10:00:00Z",
		})
		if err := os.WriteFile(filepath.Join(newRoot, migrationProvenance), prov, 0600); err != nil {
			t.Fatal(err)
		}

		// 5a. Modify an uploaded file in newRoot/current -> MUST fail and mention recovery sources!
		newUpload := filepath.Join(newRoot, "current", "uploads", "avatar.txt")
		if err := os.WriteFile(newUpload, []byte("tampered-upload"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := InspectRoots(newRoot, legacyRoot, p); err == nil || !strings.Contains(err.Error(), "migrated-current-") {
			t.Fatalf("expected InspectRoots to reject modified newRoot/current with recovery hint, got err=%v", err)
		}
		if err := InstallWithMigration(newExe, newRoot, legacyRoot); err == nil {
			t.Fatal("InstallWithMigration reported success despite modified newRoot/current upload")
		}

		// 5b. Delete newRoot/current completely -> MUST fail and mention migrated-current-* / backups!
		if err := os.WriteFile(newUpload, []byte("original-upload"), 0600); err != nil {
			t.Fatal(err)
		}
		savedNewCur := filepath.Join(base, "stashed-current")
		if err := os.Rename(filepath.Join(newRoot, "current"), savedNewCur); err != nil {
			t.Fatal(err)
		}
		if _, err := InspectRoots(newRoot, legacyRoot, p); err == nil || !strings.Contains(err.Error(), "缺失") || !strings.Contains(err.Error(), "backups") {
			t.Fatalf("expected InspectRoots to reject missing newRoot/current with backup hint, got err=%v", err)
		}
		if err := InstallWithMigration(newExe, newRoot, legacyRoot); err == nil {
			t.Fatal("InstallWithMigration reported success despite missing newRoot/current")
		}

		// 5c. Restore intact newRoot/current -> resume MUST succeed and preserve original upload!
		if err := os.Rename(savedNewCur, filepath.Join(newRoot, "current")); err != nil {
			t.Fatal(err)
		}
		if err := InstallWithMigration(newExe, newRoot, legacyRoot); err != nil {
			t.Fatalf("resume failed after restoring intact newRoot/current: %v", err)
		}
		if got, err := os.ReadFile(newUpload); err != nil || string(got) != "original-upload" {
			t.Fatalf("upload lost or altered after resume: %q %v", got, err)
		}
		if _, err := os.Stat(filepath.Join(legacyRoot, migrationReceipt)); err != nil {
			t.Fatalf("missing migration receipt after resume: %v", err)
		}
		if _, err := os.Stat(filepath.Join(newRoot, migrationProvenance)); !os.IsNotExist(err) {
			t.Fatal("provenance file remained after resume")
		}
	})
}
