package probe

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"project2app/internal/build"
	"strings"
	"testing"
)

func TestColdMigrations(t *testing.T) {
	for _, engine := range []string{"sqlite", "h2", "postgresql", "mysql"} {
		t.Run(engine, func(t *testing.T) {
			base, name := os.Getenv("P2A_LAB"), engine
			if engine == "mysql" {
				base, name = os.Getenv("P2A_GENERIC"), "mini-db"
			}
			if base == "" {
				t.Skip("requires local fixture")
			}
			must := func(e error) {
				t.Helper()
				if e != nil {
					t.Fatal(e)
				}
			}
			bundle := t.TempDir()
			must(os.CopyFS(bundle, os.DirFS(filepath.Join(base, name))))
			root := t.TempDir()
			current := filepath.Join(root, "current")
			cfg := Config{Bundle: bundle, JavaHome: os.Getenv("P2A_JAVA"), MySQLHome: os.Getenv("P2A_MYSQL")}
			run := func() error {
				return persist(t.Context(), cfg, root, func(string) {}, nil, func(i *instance) error {
					if engine == "mysql" && i.project.Adapt.DDL {
						_, e := i.query(i.ctx, "p2a", i.app, "USE `"+i.project.Database+"`; CREATE TABLE IF NOT EXISTS allowed(id INT); CREATE TEMPORARY TABLE scratch(id INT); LOCK TABLES allowed WRITE; UNLOCK TABLES; DROP PROCEDURE IF EXISTS allowed_proc; CREATE PROCEDURE allowed_proc() SELECT 1; CALL allowed_proc(); DROP PROCEDURE allowed_proc; DROP TRIGGER IF EXISTS allowed_trigger; CREATE TRIGGER allowed_trigger BEFORE INSERT ON allowed FOR EACH ROW SET NEW.id=NEW.id; DROP TRIGGER allowed_trigger;")
						return e
					}
					return nil
				})
			}
			must(run())
			for _, d := range []string{"storage", "files", "upload-dir", "custom"} {
				must(os.MkdirAll(filepath.Join(current, d), 0700))
				must(os.WriteFile(filepath.Join(current, d, "sample"), []byte("kept"), 0600))
			}
			initial, e := readState(current)
			must(e)
			before, e := fingerprint(current)
			must(e)
			mf := filepath.Join(bundle, "manifest.json")
			raw, e := os.ReadFile(mf)
			must(e)
			set := func(label, sql string) {
				var m build.Report
				must(json.Unmarshal(raw, &m))
				m.Project.Adapt.DDL = engine == "mysql"
				m.Project.Scripts = append(m.Project.Scripts, label)
				n := fmt.Sprintf("sql/%04d.sql", len(m.Project.Scripts))
				must(os.WriteFile(filepath.Join(bundle, n), []byte(sql), 0600))
				m.Files = append(m.Files, build.Entry{Path: n, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(sql))), Bytes: int64(len(sql))})
				bytes, e := json.Marshal(m)
				must(e)
				must(os.WriteFile(mf, bytes, 0600))
				must(build.Verify(bundle))
			}
			const sql = "CREATE TABLE migration_once (id INT);"
			set("other.sql", sql)
			if !errors.Is(run(), incompatible) {
				t.Fatal("unmarked change allowed")
			}
			set("V2__note.sql", sql+" INSERT INTO missing_table VALUES(1);")
			if e = run(); e == nil || !strings.Contains(e.Error(), "原数据未切换") {
				t.Fatalf("missing failure %v", e)
			}
			after, e := fingerprint(current)
			must(e)
			if before != after {
				t.Fatal("original changed on failure")
			}
			set("V2__note.sql", sql)
			must(BeforeUpgrade(root, bundle))
			must(run())
			must(run())
			st, e := readState(current)
			must(e)
			if st.Schema == initial.Schema {
				t.Fatal("no receipt")
			}
			id := backups(root)[0]
			for _, d := range []string{"storage", "files", "upload-dir", "custom"} {
				b, e := os.ReadFile(filepath.Join(current, d, "sample"))
				must(e)
				if string(b) != "kept" {
					t.Fatal(d)
				}
				if d != "custom" {
					_, e = os.Stat(filepath.Join(root, "backups", id, "snapshot", d, "sample"))
					must(e)
				}
			}
			_, e = VerifyBackup(t.Context(), root, id, bundle)
			must(e)
			set("V2__note.sql", sql+" SELECT 1;")
			if !errors.Is(run(), incompatible) {
				t.Fatal("rewritten migration accepted")
			}
		})
	}
}
