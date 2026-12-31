package probe_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runcask/internal/build"
	"runcask/internal/detect"
	"runcask/internal/jvm"
	"runcask/internal/probe"
	"strings"
	"testing"
	"time"
)

func TestPersistentNativeUpgrade(t *testing.T) {
	for _, db := range []string{"sqlite", "postgresql"} {
		t.Run(db, func(t *testing.T) {
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			src := t.TempDir()
			state := filepath.Join(t.TempDir(), "数据 1")
			write := func(name, body string) { t.Helper(); must(os.WriteFile(filepath.Join(src, name), []byte(body), 0600)) }
			switch db {
			case "sqlite":
				node := jvm.FindNode()
				if node == "" || exec.CommandContext(t.Context(), node, "-e", "require('node:sqlite')").Run() != nil {
					t.Skip("requires Node.js with SQLite")
				}
				write("package.json", `{"name":"app","main":"server.js"}`)
				write("server.js", `const {DatabaseSync} = require('node:sqlite')
const db = new DatabaseSync(process.env.SQLITE_PATH)
require('node:http').createServer((req,res)=>{
  if (req.url === '/health') return res.end('ok')
  db.exec('UPDATE visits SET total=total+1')
  res.end(String(db.prepare('SELECT total FROM visits').get().total))
}).listen(Number(process.env.PORT),process.env.HOST)`)
			case "postgresql":
				wheels := os.Getenv("P2A_PYTHON_WHEELS")
				if wheels == "" || jvm.FindPython() == "" {
					t.Skip("requires Python, Flask and pg8000 wheels")
				}
				if _, err := os.Stat(jvm.Bin(filepath.Join(jvm.Portable(), "pg17"), "postgres")); err != nil {
					t.Skip("requires portable PostgreSQL")
				}
				t.Setenv("PIP_FIND_LINKS", wheels)
				t.Setenv("PIP_NO_INDEX", "1")
				t.Setenv("PIP_DISABLE_PIP_VERSION_CHECK", "1")
				write("requirements.txt", "Flask\npg8000\n")
				write("app.py", `from flask import Flask
import os, pg8000.dbapi
app = Flask(__name__)
@app.route('/health')
def health(): return "ok"
@app.route('/visit')
def visit():
    db=pg8000.dbapi.connect(host=os.environ["DB_HOST"],port=int(os.environ["DB_PORT"]),database=os.environ["DB_NAME"],user=os.environ["DB_USER"],password=os.environ["DB_PASSWORD"])
    try:
        cursor=db.cursor()
        cursor.execute("UPDATE visits SET total=total+1 RETURNING total")
        value=cursor.fetchone()[0]
        db.commit()
        return str(value)
    finally:
        db.close()
`)
			}
			opts := build.Options{Offline: true, Choices: detect.Choices{DB: db, Health: "/health"}}
			version := func(file, sql string) string {
				t.Helper()
				write(file, sql)
				opts.Choices.SQL = strings.TrimSpace(opts.Choices.SQL + "\n" + file)
				out := filepath.Join(t.TempDir(), "bundle")
				_, err := build.Run(t.Context(), src, out, opts)
				must(err)
				must(build.Verify(out))
				return out
			}
			launch := func(bundle string, want int) error {
				t.Helper()
				ctx, stop := context.WithTimeout(t.Context(), 45*time.Second)
				defer stop()
				observed := ""
				err := probe.Persistent(ctx, probe.Config{Bundle: bundle}, state, func(string) {}, func(origin string) {
					defer stop()
					code, body := httpGetBody(t, origin+"/visit")
					if code != 200 {
						t.Errorf("visit returned HTTP %d", code)
					}
					observed = body
				})
				if err == nil && observed != fmt.Sprint(want) {
					t.Fatalf("got %q want %d", observed, want)
				}
				must(build.Verify(bundle))
				return err
			}
			first := version("init.sql", "CREATE TABLE visits(total INTEGER NOT NULL); INSERT INTO visits VALUES(0);")
			must(launch(first, 1))
			second := version("V2__increase.sql", "UPDATE visits SET total=total+10;")
			must(probe.BeforeUpgrade(state, second))
			ids := probe.Backups(state)
			if len(ids) == 0 {
				t.Fatal("missing first backup")
			}
			_, err := probe.VerifyBackup(t.Context(), state, ids[0], first)
			must(err)
			must(launch(second, 12))
			must(launch(second, 13))
			if probe.BeforeUpgrade(state, first) == nil {
				t.Fatal("incompatible downgrade accepted")
			}
			broken := version("V3__bad.sql", "UPDATE visits SET total=1000; INSERT INTO missing_table VALUES(1);")
			if err := launch(broken, -1); err == nil || !strings.Contains(err.Error(), "增量迁移失败") {
				t.Fatalf("expected migration error, got %v", err)
			}
			must(launch(second, 14))
			// The install must not be downgraded. Restore the old snapshot
			// against the current version and replay only its pending migrations.
			if _, err = probe.RestoreBackup(state, ids[0], first); err == nil {
				t.Fatal("restore allowed a downgrade")
			}
			_, err = probe.VerifyBackup(t.Context(), state, ids[0], second)
			must(err)
			_, err = probe.RestoreBackup(state, ids[0], second)
			must(err)
			must(launch(second, 12))
			must(launch(second, 13))
		})
	}
}
