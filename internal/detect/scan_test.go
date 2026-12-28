package detect

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSQL(t *testing.T) {
	for _, tc := range []struct{ label, script, expected string }{
		{"valid", "source first.sql;\nsource second.sql;", ""},
		{"loop", "source init.sql;", "SQL_PATH"},
		{"nested escape", "source ../outer.sql;", "SQL_PATH"},
		{"absolute", "source /tmp/outer.sql;", "SQL_PATH"},
		{"missing", "source unknown.sql;", "INPUT_MISSING"},
		{"duplicate", "source first.sql;\nsource first.sql;", "SQL_PATH"},
		{"different db", "use other;", "SQL_DB"},
		{"unsupported", "source bad.sql; extra", "SQL_FORMAT"},
		{"tab escape", "source\t../outer.sql;", "SQL_PATH"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			d := t.TempDir()
			sql := filepath.Join(d, "backend", "sql")
			if e := os.MkdirAll(sql, 0700); e != nil {
				t.Fatal(e)
			}
			for f, body := range map[string]string{"init.sql": "USE demo;\n" + tc.script, "first.sql": "-- note\nDROP TABLE data;", "second.sql": "-- source first.sql;"} {
				if e := os.WriteFile(filepath.Join(sql, f), []byte(body), 0600); e != nil {
					t.Fatal(e)
				}
			}
			r, e := os.OpenRoot(d)
			if e != nil {
				t.Fatal(e)
			}
			defer r.Close()
			p := Project{Evidence: map[string]string{}}
			p.sql(r)
			if tc.expected == "" {
				if !p.Ready() || !slices.Equal(p.Scripts, []string{"init.sql", "first.sql", "second.sql"}) || !slices.Equal(p.Destructive, []string{"first.sql"}) {
					t.Fatal(p)
				}
			} else if !slices.ContainsFunc(p.Findings, func(f Finding) bool { return f.Code == tc.expected && f.Level == "error" }) {
				t.Fatal(p.Findings)
			}
		})
	}
}
func TestMissingSources(t *testing.T) {
	if Scan(t.TempDir()).Ready() {
		t.Fatal("empty source")
	}
}
func TestC2CBaseline(t *testing.T) {
	d := os.Getenv("P2A_TEST_C2C")
	if d == "" {
		t.Skip("set P2A_TEST_C2C to scan a private working copy")
	}
	p := Scan(d)
	if !p.Ready() || p.Module != "ruoyi-admin" || p.API != "/prod-api" || p.Router != "history" || p.Database != "ry-vue" || len(p.Scripts) != 16 || len(p.Destructive) != 3 || len(p.Modules) != 7 || !p.Redis || !p.Upload || !strings.HasPrefix(p.Vue, "3.") {
		t.Fatal(p)
	}
}
