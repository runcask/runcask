package detect

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestDetectPythonProjects(t *testing.T) {
	t.Run("FastAPI with SQLite and Redis", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "requirements.txt", "fastapi==0.115.0\nuvicorn==0.30.0\nredis==5.0.0\n")
		writeFile(t, dir, "main.py", "from fastapi import FastAPI\nimport sqlite3\napp = FastAPI()\n")
		p := Inspect(dir, Choices{})
		if !p.Ready() {
			t.Fatalf("expected ready FastAPI project, findings: %+v", p.Findings)
		}
		if !p.IsPython() || p.IsJava() {
			t.Fatalf("expected IsPython=true IsJava=false, got Tool=%q", p.Adapt.Tool)
		}
		if p.Engine() != "fastapi" {
			t.Fatalf("expected framework fastapi, got %q", p.Engine())
		}
		if p.Adapt.StartFile != "main:app" {
			t.Fatalf("expected StartFile main:app, got %q", p.Adapt.StartFile)
		}
		if p.DBKind != "sqlite" || !p.Redis {
			t.Fatalf("expected sqlite + redis, got DBKind=%q Redis=%v", p.DBKind, p.Redis)
		}
		if p.UsesJDBC() || !p.UsesManagedSQL() || p.MySQL() {
			t.Fatalf("unexpected DB flags: UsesJDBC=%v UsesManagedSQL=%v MySQL=%v", p.UsesJDBC(), p.UsesManagedSQL(), p.MySQL())
		}
	})

	t.Run("Django project", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "requirements.txt", "Django>=5.0\npsycopg[binary]\n")
		writeFile(t, dir, "manage.py", "#!/usr/bin/env python\nimport django\n")
		p := Inspect(dir, Choices{})
		if !p.Ready() {
			t.Fatalf("expected ready Django project, findings: %+v", p.Findings)
		}
		if p.Engine() != "django" || p.DBKind != "postgresql" || !p.PostgreSQL() {
			t.Fatalf("unexpected django plan: fw=%q db=%q pg=%v", p.Engine(), p.DBKind, p.PostgreSQL())
		}
		if p.UsesJDBC() {
			t.Fatal("python postgresql must not require Java JDBC drivers")
		}
	})

	t.Run("Python rejects H2", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "server.py", "print('ok')\n")
		p := Inspect(dir, Choices{DB: "h2"})
		if p.Ready() {
			t.Fatal("expected Python + H2 to be rejected")
		}
	})
}

func TestDetectNodeProjectsAndJavaFrontendSeparation(t *testing.T) {
	t.Run("Express backend with build script is not misdetected as static frontend", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "package.json", `{
			"name": "express-api",
			"scripts": {"build": "tsc", "start": "node dist/server.js"},
			"dependencies": {"express": "^4.21.0", "mysql2": "^3.11.0"}
		}`)
		writeFile(t, dir, "package-lock.json", `{"lockfileVersion": 3}`)
		p := Inspect(dir, Choices{})
		if !p.Ready() {
			t.Fatalf("expected ready Express project, findings: %+v", p.Findings)
		}
		if !p.IsNode() || p.Engine() != "express" {
			t.Fatalf("expected node/express, got tool=%q fw=%q", p.Adapt.Tool, p.Engine())
		}
		if p.Adapt.Frontend != "" {
			t.Fatalf("node backend at root must not be misdetected as Frontend, got %q", p.Adapt.Frontend)
		}
		if p.Adapt.StartFile != "dist/server.js" || p.Adapt.NodeBuild != "build" {
			t.Fatalf("unexpected node plan: start=%q build=%q", p.Adapt.StartFile, p.Adapt.NodeBuild)
		}
		if !p.MySQL() {
			t.Fatalf("expected mysql detection from mysql2 dep, got db=%q kind=%q", p.Database, p.DBKind)
		}
	})

	t.Run("Java backend plus Vite frontend does not conflict with Node detection", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "backend/pom.xml", `<project><artifactId>demo</artifactId><properties><java.version>17</java.version></properties></project>`)
		writeFile(t, dir, "frontend/package.json", `{
			"name": "ui",
			"scripts": {"build": "vite build"},
			"dependencies": {"vue": "^3.4.0"},
			"devDependencies": {"vite": "^5.0.0"}
		}`)
		writeFile(t, dir, "frontend/package-lock.json", `{"lockfileVersion": 3}`)
		p := Inspect(dir, Choices{})
		if !p.Ready() {
			t.Fatalf("Java + Vite repo regressed: %+v", p.Findings)
		}
		if !p.IsJava() || p.Adapt.Backend != "backend" || p.Adapt.Frontend != "frontend" {
			t.Fatalf("unexpected fullstack java plan: tool=%q back=%q front=%q", p.Adapt.Tool, p.Adapt.Backend, p.Adapt.Frontend)
		}
	})

	t.Run("Fullstack Python backend plus static frontend", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "backend/server.py", "print('hello')\n")
		writeFile(t, dir, "frontend/dist/index.html", "<!doctype html><html><body>hi</body></html>")
		p := Inspect(dir, Choices{})
		if !p.Ready() {
			t.Fatalf("expected ready Python + static frontend, findings: %+v", p.Findings)
		}
		if !p.IsPython() || p.Adapt.Backend != "backend" || p.Adapt.Frontend != "frontend/dist" {
			t.Fatalf("unexpected plan: tool=%q back=%q front=%q", p.Adapt.Tool, p.Adapt.Backend, p.Adapt.Frontend)
		}
	})
}

func TestPythonCommentNotMisclassified(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "requirements.txt", "# lightweight stdlib server, no fastapi, flask, django, or redis needed\n")
	writeFile(t, dir, "server.py", "# not using fastapi or psycopg\nfrom http.server import HTTPServer\n")
	p := Inspect(dir, Choices{})
	if !p.Ready() {
		t.Fatalf("expected ready project, findings: %+v", p.Findings)
	}
	if p.Engine() != "python" {
		t.Fatalf("comments misclassified Python framework as %q", p.Engine())
	}
	if p.Redis || p.Database != "" {
		t.Fatalf("comments misdetected redis=%v db=%q", p.Redis, p.Database)
	}
}

func TestValidatePolyglotStart(t *testing.T) {
	valid := []struct {
		tool, fw, file string
		args           []string
	}{
		{"python", "python", "server.py", []string{"server.py"}},
		{"python", "python", "server.py", nil},
		{"python", "fastapi", "main:app", []string{"-m", "uvicorn", "main:app", "--host", "127.0.0.1", "--port", "${PORT}"}},
		{"python", "flask", "app.py", []string{"-m", "flask", "--app", "app:app", "run", "--host", "127.0.0.1", "--port", "${PORT}", "--no-reload"}},
		{"python", "django", "manage.py", []string{"manage.py", "runserver", "127.0.0.1:${PORT}", "--noreload"}},
		{"node", "node", "server.js", []string{"server.js"}},
		{"node", "nextjs", "node_modules/next/dist/bin/next", []string{"node_modules/next/dist/bin/next", "start", "-H", "127.0.0.1", "-p", "${PORT}"}},
	}
	for _, tc := range valid {
		if err := ValidatePolyglotStart(tc.tool, tc.fw, tc.file, tc.args); err != nil {
			t.Fatalf("expected valid start %+v, got err: %v", tc, err)
		}
	}

	invalid := []struct {
		tool, fw, file string
		args           []string
	}{
		{"python", "python", "server.py", []string{"-c", "import os; os.system('id')"}},
		{"python", "fastapi", "main:app", []string{"-m", "http.server", "8000"}},
		{"python", "fastapi", "main:app", nil},
		{"python", "python", "../evil.py", []string{"../evil.py"}},
		{"node", "node", "server.js", []string{"-e", "require('child_process').execSync('id')"}},
		{"node", "node", "server.js", []string{"-r", "./evil.js", "server.js"}},
		{"node", "node", "server.js", []string{"server.js", "--inspect=0.0.0.0:9229"}},
	}
	for _, tc := range invalid {
		if err := ValidatePolyglotStart(tc.tool, tc.fw, tc.file, tc.args); err == nil {
			t.Fatalf("expected rejection for tampered start %+v", tc)
		}
	}
}

func TestServicesRejectNonJava(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "server.py", "print('hi')\n")
	p := InspectService(dir, 17)
	if p.Ready() {
		t.Fatal("expected InspectService to reject Python backend")
	}

	groupDir := t.TempDir()
	writeFile(t, groupDir, "runcask.json", `{"main":"main-app","services":[{"name":"helper","dir":"py-helper","route":"/py"}]}`)
	writeFile(t, groupDir, "main-app/pom.xml", `<project><artifactId>main</artifactId><properties><java.version>17</java.version></properties></project>`)
	writeFile(t, groupDir, "py-helper/server.py", "print('hi')\n")
	gp := Inspect(groupDir, Choices{})
	if gp.Ready() {
		t.Fatal("expected runcask.json with Python auxiliary service to fail scan")
	}
}
