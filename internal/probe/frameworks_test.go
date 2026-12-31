package probe_test

import (
	"context"
	"os"
	"path/filepath"
	"runcask/internal/audit"
	"runcask/internal/build"
	"runcask/internal/detect"
	"runcask/internal/jvm"
	"runcask/internal/probe"
	"strings"
	"testing"
	"time"
)

// Supply P2A_PYTHON_WHEELS with an offline wheelhouse of Flask, FastAPI,
// Uvicorn, Django and pg8000 (including dependencies) for the active Python.
// The optional MySQL + Redis case also needs PyMySQL[rsa], redis and P2A_PY_MYSQL_QA.
func TestOfflinePythonFrameworks(t *testing.T) {
	wheels := os.Getenv("P2A_PYTHON_WHEELS")
	if wheels == "" {
		t.Skip("requires an offline Python wheelhouse")
	}
	t.Setenv("PIP_FIND_LINKS", wheels)
	t.Setenv("PIP_NO_INDEX", "1")
	t.Setenv("PIP_DISABLE_PIP_VERSION_CHECK", "1")
	for _, tc := range []struct{ name, entry, requirements, code, db string }{
		{"flask", "server.py", "Flask", `from flask import Flask
site = Flask(__name__)
@site.route('/health')
def health(): return "runcask-ok"
if __name__ == '__main__':
    site.run()
`, "none"},
		{"flask-factory", "app.py", "Flask", `from flask import Flask
def create_app():
    app = Flask(__name__)
    @app.route('/health')
    def health(): return 'runcask-ok'
    return app
`, "none"},
		{"fastapi", "main.py", "fastapi\nuvicorn", `from fastapi import FastAPI
api = FastAPI()
@api.get('/health')
async def health(): return "runcask-ok"
if __name__ == '__main__':
    import uvicorn
    uvicorn.run(api)
`, "none"},
		{"django", "manage.py", "Django", `import os, sys
from django.conf import settings
from django.http import HttpResponse
from django.urls import path
from django.core.management import execute_from_command_line
settings.configure(SECRET_KEY=os.urandom(32).hex(),DEBUG=False,ALLOWED_HOSTS=['127.0.0.1'],ROOT_URLCONF=__name__,MIDDLEWARE=[],INSTALLED_APPS=[])
urlpatterns = [path('health',lambda request:HttpResponse("runcask-ok"))]
execute_from_command_line(sys.argv)
`, "none"},
		{"flask-mysql-redis", "app.py", "Flask\nPyMySQL[rsa]\nredis", `import os, pymysql, redis
from flask import Flask
app = Flask(__name__)
@app.route('/health')
def health():
    db = pymysql.connect(host=os.environ["DB_HOST"],port=int(os.environ["DB_PORT"]),db=os.environ["DB_NAME"],user=os.environ["DB_USER"],password=os.environ["DB_PASSWORD"])
    try:
        with db.cursor() as cur:
            cur.execute("SELECT label FROM demo")
            value = cur.fetchone()[0]
        cache = redis.Redis.from_url(os.environ['REDIS_URL'],decode_responses=True)
        cache.set('demo',value,ex=30)
        return cache.get('demo')
    finally:
        db.close()
`, "mysql"},
		{"flask-postgres", "app.py", "Flask\npg8000", `import os, pg8000.dbapi
from flask import Flask
app = Flask(__name__)
@app.route('/health')
def health():
    db = pg8000.dbapi.connect(host=os.environ["DB_HOST"],port=int(os.environ["DB_PORT"]),database=os.environ["DB_NAME"],user=os.environ["DB_USER"],password=os.environ["DB_PASSWORD"])
    try:
        cursor=db.cursor()
        cursor.execute("SELECT value FROM demo")
        return cursor.fetchone()[0]
    finally:
        db.close()
`, "postgresql"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			add := func(name, body string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			opts := build.Options{Offline: true, Choices: detect.Choices{DB: tc.db, Health: "/health"}}
			cfg := probe.Config{}
			if tc.db == "mysql" {
				if os.Getenv("P2A_PY_MYSQL_QA") == "" {
					t.Skip("requires PyMySQL[rsa], redis, MySQL 8.4 and Redis")
				}
				cfg.MySQLHome = os.Getenv("P2A_MYSQL")
				cfg.Cache = os.Getenv("P2A_REDIS")
				opts.Choices.SQL = "init.sql"
				add("init.sql", "CREATE TABLE demo(label VARCHAR(50)); INSERT INTO demo VALUES('runcask-ok');")
			}
			if tc.db == "postgresql" {
				if _, err := os.Stat(jvm.Bin(filepath.Join(jvm.Portable(), "pg17"), "postgres")); err != nil {
					t.Skip("requires portable PostgreSQL")
				}
				opts.Choices.SQL = "init.sql"
				add("init.sql", "CREATE TABLE demo(value TEXT); INSERT INTO demo VALUES('runcask-ok');")
			}
			add("requirements.txt", tc.requirements+"\n")
			add(tc.entry, tc.code)
			bundle := filepath.Join(t.TempDir(), "bundle")
			if _, err := build.Run(t.Context(), root, bundle, opts); err != nil {
				t.Fatal(err)
			}
			report, err := audit.Scan(t.Context(), bundle, false)
			if err != nil {
				t.Fatal(err)
			}
			if err = report.Check(); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
			defer cancel()
			ready := false
			cfg.Bundle = bundle
			err = probe.Persistent(ctx, cfg, t.TempDir(), func(s string) { t.Log(s) }, func(url string) {
				defer cancel()
				status, body := httpGetBody(t, url+"/health")
				ready = status == 200 && strings.Contains(body, "runcask-ok")
			})
			if err != nil || !ready {
				t.Fatalf("HTTP readiness=%v, error=%v", ready, err)
			}
			if err = build.Verify(bundle); err != nil {
				t.Fatalf("runtime modified its bundle: %v", err)
			}
		})
	}
}
