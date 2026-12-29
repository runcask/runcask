package probe

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runcask/internal/build"
	"runcask/internal/detect"
	"strings"
	"testing"
)

func makeNoDBBundle(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	jar := []byte("synthetic-jar-payload")
	if err := os.WriteFile(filepath.Join(dir, "app.jar"), jar, 0600); err != nil {
		t.Fatal(err)
	}
	jarSum := fmt.Sprintf("%x", sha256.Sum256(jar))
	rep := build.Report{
		Project: detect.Project{
			Version: detect.Version,
			Name:    "http-nodb",
			Adapt: &detect.Plan{
				Framework: "http",
				Tool:      "jar",
				Jar:       "app.jar",
				Entry:     "/",
				Runtime:   17,
			},
		},
		Files: []build.Entry{
			{Path: "app.jar", SHA256: jarSum, Bytes: int64(len(jar))},
		},
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLegacyNoDBStateCompatibility(t *testing.T) {
	t.Setenv("P2A_STATE_KEY_DIR", filepath.Join(t.TempDir(), "keys"))
	bundle := makeNoDBBundle(t)

	schemas := []struct {
		name   string
		schema string
	}{
		{"legacy_project2app", schemaHash(legacyNoDBP2A)},
		{"legacy_project2app_unprefixed", fmt.Sprintf("%x", sha256.Sum256([]byte(legacyNoDBP2A)))},
		{"legacy_runcask_154", schemaHash(legacyNoDBRC)},
		{"current_brand_neutral", schemaHash(noDB)},
	}

	sql, err := seedText(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if sql != noDB {
		t.Fatalf("expected brand-neutral noDB marker, got %q", sql)
	}

	for _, tc := range schemas {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			cur := filepath.Join(root, "current")
			if err := os.MkdirAll(filepath.Join(cur, "data"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(cur, "uploads"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(cur, "uploads", "note.txt"), []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			st := state{
				Master: strings.Repeat("a", 64),
				App:    strings.Repeat("b", 64),
				Schema: tc.schema,
			}
			if err := saveState(cur, st); err != nil {
				t.Fatal(err)
			}

			// 1. Startup state check & schema equivalence
			got, err := readState(cur)
			if err != nil {
				t.Fatalf("readState failed for %s: %v", tc.name, err)
			}
			if !sameSchema(got.Schema, schemaHash(sql)) {
				t.Fatalf("sameSchema returned false for %s vs current", tc.name)
			}

			// 2. Backup
			backupID, err := Manage(root, "backup", "")
			if err != nil {
				t.Fatalf("backup failed for %s: %v", tc.name, err)
			}

			// 3. VerifyBackup
			check, err := VerifyBackup(t.Context(), root, backupID, bundle)
			if err != nil {
				t.Fatalf("VerifyBackup failed for %s: %v", tc.name, err)
			}
			if check.Engine != "无数据库" {
				t.Fatalf("expected engine 无数据库, got %q", check.Engine)
			}

			// 4. BeforeUpgrade (must accept without failing incompatible and create upgrade backup)
			if err := BeforeUpgrade(root, bundle); err != nil {
				t.Fatalf("BeforeUpgrade failed for %s: %v", tc.name, err)
			}

			// 5. RestoreBackup
			if _, err := RestoreBackup(root, backupID, bundle); err != nil {
				t.Fatalf("RestoreBackup failed for %s: %v", tc.name, err)
			}
			if raw, err := os.ReadFile(filepath.Join(cur, "uploads", "note.txt")); err != nil || string(raw) != "keep" {
				t.Fatalf("user file lost after restore: %q %v", raw, err)
			}
		})
	}

	// Ensure non-noDB schemas are still rejected as incompatible with noDB.
	if sameSchema(schemaHash(noDB), "sqlite-"+strings.Repeat("0", 64)) {
		t.Fatal("noDB erroneously matched sqlite schema")
	}
	if sameSchema(schemaHash(noDB), schemaHash("CREATE DATABASE IF NOT EXISTS `shop`;\n")) {
		t.Fatal("noDB erroneously matched mysql schema")
	}
}
