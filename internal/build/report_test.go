package build

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"runcask/internal/detect"
	"strings"
	"testing"
)

func TestReportEscapesHTML(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"app.jar", "web/index.html", "sql/init.sql"} {
		put(t, filepath.Join(dir, f), "test")
	}
	files, e := inventory(dir)
	if e != nil {
		t.Fatal(e)
	}
	r := Report{Project: detect.Project{Version: detect.Version, Name: "<script>test</script>"}, BuiltUTC: "2026-12-18T00:00:00Z", Files: files}
	b, _ := json.Marshal(r)
	put(t, filepath.Join(dir, "manifest.json"), string(b))
	var out bytes.Buffer
	if e := HTML(&out, dir); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(out.String(), r.Project.Name) || !strings.Contains(out.String(), "&lt;script&gt;") {
		t.Fatal("unsafe HTML")
	}
	put(t, filepath.Join(dir, "app.jar"), "extra")
	if HTML(&out, dir) == nil {
		t.Fatal("tampered bundle must not receive a success report")
	}
}

func TestReportShowsActualRuntimeAndDatabase(t *testing.T) {
	for _, tc := range []struct{ tool, kind, backend, database string }{
		{"python", "sqlite", "Python 3", "SQLite"},
		{"python", "postgresql", "Python 3", "PostgreSQL 17"},
		{"node", "", "Node.js", "无数据库"},
		{"gradle", "h2", "Java 17", "H2"},
		{"maven", "", "Java 17", "MySQL"},
	} {
		t.Run(tc.tool+"-"+tc.kind, func(t *testing.T) {
			root := t.TempDir()
			put(t, filepath.Join(root, "app"), "fixture")
			entries, err := inventory(root)
			if err != nil {
				t.Fatal(err)
			}
			p := detect.Project{Version: detect.Version, Database: "demo", DBKind: tc.kind, Adapt: &detect.Plan{Tool: tc.tool, Runtime: 17}}
			r := Report{Project: p, BuiltUTC: "2026-12-18T00:00:00Z", Files: entries}
			if tc.tool == "node" {
				r.Project.Database = ""
				r.Project.Adapt.NodeManager = "pnpm"
				r.Node = "v24"
				r.NPM = "10.0"
			}
			if tc.tool == "python" {
				r.Python = "Python 3.12"
			}
			raw, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			put(t, filepath.Join(root, "manifest.json"), string(raw))
			var html bytes.Buffer
			if err := HTML(&html, root); err != nil {
				t.Fatal(err)
			}
			page := html.String()
			if !strings.Contains(page, tc.backend) || !strings.Contains(page, tc.database) || (!p.IsJava() && strings.Contains(page, "Java 17")) || (tc.database != "MySQL" && strings.Contains(page, "MySQL")) {
				t.Fatal("runtime or database label incorrect")
			}
			if p.IsNode() && !strings.Contains(page, "pnpm 10.0") {
				t.Fatal("lost package manager")
			}
			if p.IsPython() && !strings.Contains(page, "Python 3.12") {
				t.Fatal("lost interpreter version")
			}
		})
	}
}
