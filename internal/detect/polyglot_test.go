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

func TestPolyglotEntrypointSelection(t *testing.T) {
	for _, tc := range []struct {
		name, filename, contents, pkg string
		choices                       Choices
		tool, start, arg              string
	}{
		{"main-path", "lib/http.mjs", "", "{\"main\":\"./lib/http.mjs\"}", Choices{}, "node", "lib/http.mjs", "lib/http.mjs"},
		{"start-path", "api/listen.cjs", "", "{\"scripts\":{\"start\":\"node ./api/listen.cjs\"}}", Choices{}, "node", "api/listen.cjs", "api/listen.cjs"},
		{"npm-default", "server.js", "", "{\"main\":\"index.js\"}", Choices{}, "node", "server.js", "server.js"},
		{"prebuilt", "dist/main.js", "", "{}", Choices{}, "node", "dist/main.js", "dist/main.js"},
		{"node-override", "custom.js", "", "{}", Choices{Module: "custom.js"}, "node", "custom.js", "custom.js"},
		{"python-override", "run.py", "print('ok')", "", Choices{Module: "run.py"}, "python", "run.py", "run.py"},
		{"node-build", "index.js", "", "{\"scripts\":{\"build\":\"node build.js\"}}", Choices{}, "node", "index.js", "index.js"},
		{"django", "manage.py", "import django", "", Choices{}, "python", "manage.py", "manage.py"},
		{"flask-guard", "server.py", "from flask import Flask\napi = Flask(__name__)\nif __name__ == '__main__':\n api.run()\n", "", Choices{}, "python", "server.py", "-m"},
		{"fastapi-guard", "main.py", "from fastapi import FastAPI\nweb = FastAPI()\nif __name__ == '__main__':\n import uvicorn\n uvicorn.run(web)\n", "", Choices{}, "python", "main:web", "-m"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, tc.filename, tc.contents)
			if tc.pkg != "" {
				writeFile(t, dir, "package.json", tc.pkg)
			}
			if tc.name == "django" {
				writeFile(t, dir, "app.py", "import django")
			}
			p := Inspect(dir, tc.choices)
			if !p.Ready() {
				t.Fatalf("not ready: %+v", p.Findings)
			}
			a := p.Adapt
			if a.Tool != tc.tool || a.StartFile != tc.start || len(a.StartArgs) == 0 || a.StartArgs[0] != tc.arg {
				t.Fatalf("%s start %s %v", a.Tool, a.StartFile, a.StartArgs)
			}
			if tc.name == "node-build" && a.NodeManager != "npm" {
				t.Fatal("build script requires a package manager")
			}
			if err := ValidatePolyglotStart(a.Tool, a.Framework, a.StartFile, a.StartArgs); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A local variable created inside a factory cannot be imported as module:app.
func TestPythonImportTargets(t *testing.T) {
	for _, tc := range []struct{ name, src, fw, target, db string }{
		{"factory", "from flask import Flask\ndef create_app():\n    app = Flask(__name__)\n    return app\n", "flask", "app", ""},
		{"qualified", "import flask\nsite = flask.Flask(__name__)\n", "flask", "app:site", ""},
		{"asgi", "import fastapi\nservice = fastapi.FastAPI()\n", "fastapi", "app:service", ""},
		{"pg8000", "from flask import Flask\nimport pg8000.dbapi\nsite = Flask(__name__)\n", "flask", "app:site", "postgresql"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := t.TempDir()
			writeFile(t, d, "app.py", tc.src)
			p := Inspect(d, Choices{})
			if p.Adapt == nil || p.Engine() != tc.fw || (tc.db != "" && p.DBKind != tc.db) {
				t.Fatalf("unexpected plan %+v db=%q", p.Adapt, p.DBKind)
			}
			a := p.Adapt
			if tc.fw == "flask" {
				if len(a.StartArgs) < 4 || a.StartArgs[3] != tc.target {
					t.Errorf("wrong Flask object %q", a.StartArgs)
				}
			} else if a.StartFile != tc.target {
				t.Errorf("wrong ASGI object %s", a.StartFile)
			}
		})
	}
}

func TestMixedWebServers(t *testing.T) {
	for _, tc := range []struct{ tool, entry, code, start string }{
		{"node", "server.js", "require('node:http')", "node ./server.js"},
		{"python", "server.py", "from http.server import HTTPServer", "vite"},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, tc.entry, tc.code)
			writeFile(t, root, "package.json", `{"scripts":{"start":"`+tc.start+`","build":"vite build"},"devDependencies":{"vite":"1.0.0"}}`)
			writeFile(t, root, "package-lock.json", "{}")
			p := Inspect(root, Choices{})
			if !p.Ready() || p.Adapt == nil || p.Adapt.Tool != tc.tool || p.Adapt.StartFile != tc.entry {
				t.Fatalf("cannot find HTTP server: %+v %+v", p.Adapt, p.Findings)
			}
		})
	}
}

func TestRejectInconsistentLaunch(t *testing.T) {
	for _, tc := range []struct {
		tool, fw, file string
		args           []string
	}{
		{"python", "python", "-q", nil},
		{"node", "node", "--version", []string{"--version"}},
		{"python", "python", "server${PORT}.py", nil},
		{"node", "node", ".", nil},
		{"python", "fastapi", "main..app:service", []string{"-m", "uvicorn", "main..app:service", "--host", "127.0.0.1", "--port", "${PORT}"}},
		{"python", "flask", "app.py", []string{"-m", "flask", "--app", "other:site", "run", "--host", "127.0.0.1", "--port", "${PORT}", "--no-reload"}},
		{"python", "python", "app.py", []string{"app.py", "runserver", "127.0.0.1:${PORT}", "--noreload"}},
		{"node", "express", "server.js", []string{"server.js", "start", "-H", "127.0.0.1", "-p", "${PORT}"}},
	} {
		if err := ValidatePolyglotStart(tc.tool, tc.fw, tc.file, tc.args); err == nil {
			t.Errorf("accepted inconsistent %s start for %s", tc.fw, tc.file)
		}
	}
}

func TestNodePackageInstallSelection(t *testing.T) {
	for _, field := range []string{"optionalDependencies", "peerDependencies"} {
		dir := t.TempDir()
		writeFile(t, dir, "package.json", `{"`+field+`":{"helper":"1.0.0"}}`)
		writeFile(t, dir, "server.js", "")
		p := Inspect(dir, Choices{})
		if !p.Ready() || p.Adapt.NodeManager != "npm" {
			t.Fatal(field, p.Findings)
		}
		writeFile(t, dir, "npm-shrinkwrap.json", "{}")
		writeFile(t, dir, "package-lock.json", "{}")
		p = Inspect(dir, Choices{})
		if !p.Ready() || p.Adapt.NodeManager != "npm" {
			t.Fatal(field, p.Findings)
		}
		for _, f := range p.Findings {
			if f.Code == "NODE_LOCK" {
				t.Fatal(f)
			}
		}
		writeFile(t, dir, "yarn.lock", "")
		if Inspect(dir, Choices{}).Ready() {
			t.Fatal("ambiguous npm/yarn lockfiles accepted")
		}
	}
}

func TestNodeWorkspacesWithoutRootDependencies(t *testing.T) {
	for _, body := range []string{`{"workspaces":["packages/*"]}`, `{"workspaces":{"packages":["packages/*"]}}`} {
		root := t.TempDir()
		writeFile(t, root, "server.js", "")
		writeFile(t, root, "package.json", body)
		p := Inspect(root, Choices{})
		if !p.Ready() || p.Adapt.NodeManager != "npm" {
			t.Fatal(body, p.Findings)
		}
	}
}
