package probe

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"runcask/internal/detect"
	"runcask/internal/jvm"
	"slices"
	"strings"
	"testing"
)

func TestNativeSQLiteLifecycle(t *testing.T) {
	for _, tool := range []string{"python", "node"} {
		t.Run(tool, func(t *testing.T) {
			if tool == "python" && jvm.FindPython() == "" {
				t.Skip("requires python")
			}
			if tool == "node" {
				node := jvm.FindNode()
				if node == "" || exec.CommandContext(t.Context(), node, "-e", "require('node:sqlite')").Run() != nil {
					t.Skip("requires built-in Node SQLite")
				}
				t.Setenv("RUNCASK_PYTHON", node) // using the Python fallback here would fail
			}
			i := instance{ctx: t.Context(), dir: filepath.Join(t.TempDir(), "数据 1"), project: detect.Project{DBKind: "sqlite", Adapt: &detect.Plan{Tool: tool}}}
			tables, err := i.initNativeSQLite([]detect.SQLFile{{Name: "one.sql", Text: "CREATE TABLE 访问(id INTEGER PRIMARY KEY);INSERT INTO 访问 VALUES(1);"}}, false)
			if err != nil || !slices.Equal(tables, []string{"访问"}) {
				t.Fatalf("tables=%v, error=%v", tables, err)
			}
			tables, err = i.initNativeSQLite([]detect.SQLFile{{Name: "two.sql", Text: "CREATE VIEW 历史 AS SELECT * FROM 访问;"}}, true)
			if err != nil || !slices.Equal(tables, []string{"历史", "访问"}) {
				t.Fatalf("views=%v, error=%v", tables, err)
			}
			_, err = i.initNativeSQLite([]detect.SQLFile{{Name: "three.sql", Text: "SELECT 1;"}, {Name: "four.sql", Text: "SELECT * FROM private_marker;"}}, true)
			if err == nil || !strings.Contains(err.Error(), "第 2 段 four.sql") || strings.Contains(err.Error(), "private_marker") {
				t.Fatalf("bad diagnostic: %v", err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			i.ctx = ctx
			if _, err = i.initNativeSQLite([]detect.SQLFile{{Text: "SELECT 1;"}}, true); !errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation: %v", err)
			}
		})
	}
}
