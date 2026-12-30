package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func captureDoctorJSON(t *testing.T, args []string) (int, doctorReport) {
	t.Helper()
	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	code := runDoctor(append([]string{"-json"}, args...))
	w.Close()
	os.Stdout = oldStdout
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	r.Close()
	var rep doctorReport
	if err := json.Unmarshal(buf.Bytes(), &rep); err != nil {
		t.Fatalf("failed to parse doctor JSON (%v): %s", err, buf.String())
	}
	return code, rep
}

func TestDoctorCorruptJDBCAndPostgreSQLFixHints(t *testing.T) {
	portable := t.TempDir()
	deps := t.TempDir()
	binDir := t.TempDir()
	t.Setenv("P2A_PORTABLE", portable)

	// Corrupt H2 JDBC driver, PostgreSQL JDBC driver, pg17-windows.txz, and jre.zip.
	if err := os.WriteFile(filepath.Join(portable, "h2-2.3.232.jar"), []byte("corrupt-h2"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(portable, "postgresql-42.7.15.jar"), []byte("corrupt-pg"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(portable, "pg17-windows.txz"), []byte("corrupt-txz"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deps, "jre.zip"), []byte("corrupt-jre"), 0600); err != nil {
		t.Fatal(err)
	}

	proj := t.TempDir()
	if err := os.WriteFile(filepath.Join(proj, "build.gradle"), []byte("plugins { id 'application' }\n"), 0600); err != nil {
		t.Fatal(err)
	}

	// 1. Corrupt H2 JDBC driver must recommend P2A_BACKUP_CORRUPT=1 bash tools/portable.sh h2
	code, repH2 := captureDoctorJSON(t, []string{"-deps", deps, "-bin", binDir, "-framework", "http", "-db", "h2", proj})
	if code == 0 || repH2.Ready {
		t.Fatalf("expected non-ready doctor report for corrupt H2 JDBC, got code=%d rep=%+v", code, repH2)
	}
	foundH2, foundJRE := false, false
	for _, c := range repH2.Checks {
		if c.Name == "JDBC h2" {
			foundH2 = true
			if c.OK || !strings.Contains(c.Fix, "P2A_BACKUP_CORRUPT=1 bash tools/portable.sh h2") {
				t.Fatalf("unexpected H2 JDBC check/fix: %+v", c)
			}
		}
		if c.Name == "jre.zip" {
			foundJRE = true
			if c.OK || !strings.Contains(c.Fix, "--backup-corrupt jre.zip") {
				t.Fatalf("unexpected jre.zip check/fix: %+v", c)
			}
		}
	}
	if !foundH2 || !foundJRE {
		t.Fatalf("expected JDBC h2 and jre.zip checks, got %+v", repH2.Checks)
	}

	// 2. Corrupt PostgreSQL JDBC + pg17-windows.txz must both recommend P2A_BACKUP_CORRUPT=1 bash tools/portable.sh postgresql
	_, repPG := captureDoctorJSON(t, []string{"-deps", deps, "-bin", binDir, "-framework", "http", "-db", "postgresql", proj})
	foundPGJDBC, foundPGTxz := false, false
	for _, c := range repPG.Checks {
		if c.Name == "JDBC postgresql" {
			foundPGJDBC = true
			if c.OK || !strings.Contains(c.Fix, "P2A_BACKUP_CORRUPT=1 bash tools/portable.sh postgresql") {
				t.Fatalf("unexpected PG JDBC check/fix: %+v", c)
			}
		}
		if c.Name == "pg17-windows.txz" {
			foundPGTxz = true
			if c.OK || !strings.Contains(c.Fix, "P2A_BACKUP_CORRUPT=1 bash tools/portable.sh postgresql") {
				t.Fatalf("unexpected pg17-windows.txz check/fix: %+v", c)
			}
		}
	}
	if !foundPGJDBC || !foundPGTxz {
		t.Fatalf("expected JDBC postgresql and pg17-windows.txz checks, got %+v", repPG.Checks)
	}

	// 3. Missing (not corrupt) SQLite JDBC driver must keep normal command without P2A_BACKUP_CORRUPT=1.
	_, repSQLite := captureDoctorJSON(t, []string{"-deps", deps, "-bin", binDir, "-framework", "http", "-db", "sqlite", proj})
	for _, c := range repSQLite.Checks {
		if c.Name == "JDBC sqlite" {
			if c.OK || c.Fix != "bash tools/portable.sh sqlite" {
				t.Fatalf("expected normal fix for missing SQLite JDBC, got %+v", c)
			}
		}
	}
}
