package detect

import (
	"encoding/json"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"os"
)

var (
	asgiTargetRe   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*:[A-Za-z_][A-Za-z0-9_]*$`)
	nodeStartCmdRe = regexp.MustCompile(`^node(?:\.exe)?\s+(?:--[a-zA-Z0-9_-]+(?:=[^\s]+)?\s+)*([A-Za-z0-9_./-]+\.(?:c|m)?js)$`)
	fastapiVarRe   = regexp.MustCompile(`(?m)^\s*([A-Za-z_][A-Za-z0-9_]*)\s*(?::[^=]+)?=\s*FastAPI\s*\(`)
	flaskVarRe     = regexp.MustCompile(`(?m)^\s*([A-Za-z_][A-Za-z0-9_]*)\s*(?::[^=]+)?=\s*Flask\s*\(`)
	pyMainGuardRe  = regexp.MustCompile(`(?m)^\s*if\s+__name__\s*==\s*["']__main__["']\s*:`)
)

func isPythonFramework(fw string) bool {
	return slices.Contains([]string{"fastapi", "flask", "django", "python"}, fw)
}

func isNodeFramework(fw string) bool {
	return slices.Contains([]string{"express", "nestjs", "nextjs", "fastify", "node"}, fw)
}

// ValidPolyglotStartFile checks that an entrypoint is either a local relative file path
// or a clean Python module:attr target (e.g. main:app or app.main:app).
func ValidPolyglotStartFile(s string) bool {
	if s == "" {
		return false
	}
	if local(s) {
		return true
	}
	return asgiTargetRe.MatchString(s)
}

type nodePackage struct {
	Name            string            `json:"name"`
	Main            string            `json:"main"`
	Type            string            `json:"type"`
	Scripts         map[string]string `json:"scripts"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
}

func readNodePackage(r *os.Root, dir string) (nodePackage, bool) {
	var pkg nodePackage
	raw := readSmall(r, path.Join(dir, "package.json"))
	if raw == "" || json.Unmarshal([]byte(raw), &pkg) != nil {
		return pkg, false
	}
	return pkg, true
}

func hasAnyDep(pkg nodePackage, names ...string) bool {
	for _, n := range names {
		if pkg.Dependencies[n] != "" || pkg.DevDependencies[n] != "" {
			return true
		}
	}
	return false
}

var pythonEntryCandidates = []string{
	"main.py", "app.py", "server.py", "manage.py",
	"app/main.py", "app/app.py", "src/main.py", "src/app.py", "src/server.py",
	"wsgi.py", "asgi.py",
}

func findPythonEntry(r *os.Root, dir string) string {
	for _, rel := range pythonEntryCandidates {
		if has(r, path.Join(dir, rel)) {
			return rel
		}
	}
	return ""
}

func isPythonBackend(r *os.Root, dir string) bool {
	if javaTool(r, dir) != "" {
		return false
	}
	if has(r, path.Join(dir, "manage.py")) {
		return true
	}
	entry := findPythonEntry(r, dir)
	if entry == "" {
		return false
	}
	if has(r, path.Join(dir, "requirements.txt")) || has(r, path.Join(dir, "pyproject.toml")) || has(r, path.Join(dir, "Pipfile")) {
		return true
	}
	// Allow standalone Python HTTP server projects without requirements.txt when no package.json exists.
	if !has(r, path.Join(dir, "package.json")) {
		return true
	}
	return false
}

var nodeEntryCandidates = []string{
	"server.js", "server.mjs", "server.cjs",
	"app.js", "app.mjs", "app.cjs",
	"index.js", "index.mjs", "index.cjs",
	"src/server.js", "src/index.js", "src/app.js",
	"dist/main.js", "dist/server.js", "dist/index.js",
}

func isNodeBackend(r *os.Root, dir string) bool {
	if javaTool(r, dir) != "" {
		return false
	}
	pkg, ok := readNodePackage(r, dir)
	if !ok {
		return false
	}
	// Explicit Node.js backend / SSR frameworks always qualify.
	if hasAnyDep(pkg, "express", "@nestjs/core", "fastify", "koa", "hono", "next", "nuxt", "@hapi/hapi", "hapi", "socket.io") {
		return true
	}
	// Pure static frontend build projects must NOT be mistaken for Node.js backends.
	isStaticFrontend := hasAnyDep(pkg, "vite", "react-scripts", "@vue/cli-service", "@angular/cli", "parcel", "astro") ||
		has(r, path.Join(dir, "index.html")) && (pkg.Scripts["build"] != "" || pkg.Scripts["build:prod"] != "")
	if isStaticFrontend {
		return false
	}
	if start := strings.TrimSpace(pkg.Scripts["start"]); nodeStartCmdRe.MatchString(start) {
		return true
	}
	if pkg.Main != "" && local(pkg.Main) && has(r, path.Join(dir, pkg.Main)) {
		ext := strings.ToLower(path.Ext(pkg.Main))
		if ext == ".js" || ext == ".mjs" || ext == ".cjs" {
			return true
		}
	}
	for _, cand := range []string{"server.js", "server.mjs", "server.cjs", "app.js", "index.js"} {
		if has(r, path.Join(dir, cand)) {
			return true
		}
	}
	return false
}

func detectPython(root string, r *os.Root, p *Project, o Choices, drivers *driverHints) string {
	a := p.Adapt
	p.Name = filepath.Base(root)
	if a.Backend != "" && a.Backend != "." {
		p.Name = filepath.Base(root)
	}
	p.Module = a.Backend
	if p.Module == "" {
		p.Module = "."
	}

	reqTxt := readSmall(r, path.Join(a.Backend, "requirements.txt"))
	pyproject := readSmall(r, path.Join(a.Backend, "pyproject.toml"))
	if m := regexp.MustCompile(`(?m)^\s*name\s*=\s*["']([^"']+)["']`).FindStringSubmatch(pyproject); m != nil && strings.TrimSpace(m[1]) != "" {
		p.Name = strings.TrimSpace(m[1])
	}

	entry := o.Module
	if entry != "" {
		if !local(entry) || !has(r, path.Join(a.Backend, entry)) {
			p.fail("MODULE", entry, "找不到指定的 Python 入口文件")
			return ""
		}
	} else {
		entry = findPythonEntry(r, a.Backend)
	}
	if entry == "" {
		p.fail("PYTHON_ENTRY", a.Backend, "未找到 Python 启动入口（如 main.py、app.py、server.py 或 manage.py），可在「启动模块」指定相对路径")
		return ""
	}
	entryCode := readSmall(r, path.Join(a.Backend, entry))
	hints := reqTxt + "\n" + pyproject + "\n" + entryCode
	lower := strings.ToLower(hints)

	// Determine framework.
	fw := o.Framework
	if fw == "" {
		switch {
		case path.Base(entry) == "manage.py" || strings.Contains(lower, "django"):
			fw = "django"
		case strings.Contains(lower, "fastapi") || fastapiVarRe.MatchString(entryCode):
			fw = "fastapi"
		case strings.Contains(lower, "flask") || flaskVarRe.MatchString(entryCode):
			fw = "flask"
		default:
			fw = "python"
		}
	}
	if !isPythonFramework(fw) {
		p.fail("FRAMEWORK", ".", "Python 项目仅支持 fastapi、flask、django 或 python 框架")
		return hints
	}
	a.Framework = fw

	// Build safe, structured start arguments (never shell-interpolated).
	modName := strings.TrimSuffix(strings.ReplaceAll(entry, "/", "."), ".py")
	switch fw {
	case "django":
		a.StartFile = entry
		a.StartArgs = []string{entry, "runserver", "127.0.0.1:${PORT}", "--noreload"}
	case "fastapi":
		if m := fastapiVarRe.FindStringSubmatch(entryCode); m != nil && !pyMainGuardRe.MatchString(entryCode) {
			target := modName + ":" + m[1]
			a.StartFile = target
			a.StartArgs = []string{"-m", "uvicorn", target, "--host", "127.0.0.1", "--port", "${PORT}"}
		} else if pyMainGuardRe.MatchString(entryCode) {
			a.StartFile = entry
			a.StartArgs = []string{entry}
		} else {
			target := modName + ":app"
			a.StartFile = target
			a.StartArgs = []string{"-m", "uvicorn", target, "--host", "127.0.0.1", "--port", "${PORT}"}
		}
	case "flask":
		if pyMainGuardRe.MatchString(entryCode) {
			a.StartFile = entry
			a.StartArgs = []string{entry}
		} else {
			target := modName
			if m := flaskVarRe.FindStringSubmatch(entryCode); m != nil {
				target = modName + ":" + m[1]
			}
			a.StartFile = entry
			a.StartArgs = []string{"-m", "flask", "--app", target, "run", "--host", "127.0.0.1", "--port", "${PORT}", "--no-reload"}
		}
	default:
		a.StartFile = entry
		a.StartArgs = []string{entry}
	}

	// Database & cache hints from requirements / pyproject / entrypoint.
	addDB := func(kind string) {
		if !slices.Contains(drivers.kinds, kind) {
			drivers.kinds = append(drivers.kinds, kind)
		}
	}
	if strings.Contains(lower, "pymysql") || strings.Contains(lower, "mysqlclient") || strings.Contains(lower, "mysql-connector") || strings.Contains(lower, "aiomysql") {
		addDB("mysql")
	}
	if strings.Contains(lower, "psycopg") || strings.Contains(lower, "asyncpg") {
		addDB("postgresql")
	}
	if strings.Contains(lower, "sqlite3") || strings.Contains(lower, "aiosqlite") || strings.Contains(lower, "sqlite:///") {
		addDB("sqlite")
	}
	p.Redis = regexp.MustCompile(`(?m)^\s*(?:redis|aioredis)\b`).MatchString(lower) || strings.Contains(lower, "redis_url") || strings.Contains(lower, "redis_host")
	return hints
}

func detectNode(root string, r *os.Root, p *Project, o Choices, drivers *driverHints) string {
	a := p.Adapt
	p.Name = filepath.Base(root)
	p.Module = a.Backend
	if p.Module == "" {
		p.Module = "."
	}

	pkg, ok := readNodePackage(r, a.Backend)
	if !ok {
		p.fail("PACKAGE", a.Backend, "无法读取 Node.js 后端的 package.json")
		return ""
	}
	if strings.TrimSpace(pkg.Name) != "" {
		p.Name = strings.TrimSpace(pkg.Name)
	}

	// Detect package manager if dependencies or build script exist.
	hasDeps := len(pkg.Dependencies) > 0 || len(pkg.DevDependencies) > 0
	var managers []string
	for _, entry := range [][2]string{{"package-lock.json", "npm"}, {"pnpm-lock.yaml", "pnpm"}, {"yarn.lock", "yarn"}} {
		if has(r, path.Join(a.Backend, entry[0])) {
			managers = append(managers, entry[1])
		}
	}
	if len(managers) == 1 {
		a.NodeManager = managers[0]
	} else if len(managers) > 1 {
		p.fail("LOCK", a.Backend, "Node.js 后端目录存在多个锁文件，请只保留一个（package-lock.json、pnpm-lock.yaml 或 yarn.lock）")
		return ""
	} else if hasDeps {
		// Allow npm install fallback only if lockfile is absent? Better: default to npm, warn user for reproducibility.
		a.NodeManager = "npm"
		p.warn("NODE_LOCK", a.Backend, "未找到 package-lock.json，构建将使用 npm install（建议生成锁文件确保离线可复现）")
	}

	// Determine framework.
	fw := o.Framework
	if fw == "" {
		switch {
		case hasAnyDep(pkg, "@nestjs/core"):
			fw = "nestjs"
		case hasAnyDep(pkg, "next"):
			fw = "nextjs"
		case hasAnyDep(pkg, "express"):
			fw = "express"
		case hasAnyDep(pkg, "fastify"):
			fw = "fastify"
		default:
			fw = "node"
		}
	}
	if !isNodeFramework(fw) {
		p.fail("FRAMEWORK", ".", "Node.js 项目仅支持 express、nestjs、nextjs、fastify 或 node 框架")
		return ""
	}
	a.Framework = fw

	// Build script detection (e.g. TypeScript / NestJS / Next.js).
	if pkg.Scripts["build"] != "" {
		a.NodeBuild = "build"
	}

	// Resolve entrypoint cleanly without shell interpolation.
	entry := o.Module
	if entry != "" {
		if !local(entry) {
			p.fail("MODULE", entry, "Node.js 启动入口必须是后端目录内的相对路径")
			return ""
		}
	} else if fw == "nextjs" {
		entry = "node_modules/next/dist/bin/next"
	} else if m := nodeStartCmdRe.FindStringSubmatch(strings.TrimSpace(pkg.Scripts["start"])); m != nil && local(m[1]) {
		entry = m[1]
	} else if fw == "nestjs" && a.NodeBuild != "" {
		entry = "dist/main.js"
	} else if pkg.Main != "" && local(pkg.Main) {
		entry = pkg.Main
	} else {
		for _, cand := range nodeEntryCandidates {
			if has(r, path.Join(a.Backend, cand)) {
				entry = cand
				break
			}
		}
	}
	if entry == "" {
		p.fail("NODE_ENTRY", a.Backend, "未找到 Node.js 启动入口（如 server.js、index.js 或 scripts.start 中的 node 脚本），可在「启动模块」指定相对路径")
		return ""
	}
	// If there is no build step, the entry file must already exist in source.
	if a.NodeBuild == "" && fw != "nextjs" && !has(r, path.Join(a.Backend, entry)) {
		p.fail("NODE_ENTRY", entry, "找不到 Node.js 启动入口文件")
		return ""
	}
	a.StartFile = entry
	if fw == "nextjs" {
		a.StartArgs = []string{entry, "start", "-H", "127.0.0.1", "-p", "${PORT}"}
	} else {
		a.StartArgs = []string{entry}
	}

	// Gather hints from package.json and entry file (if present).
	hints := readSmall(r, path.Join(a.Backend, "package.json"))
	if has(r, path.Join(a.Backend, entry)) {
		hints += "\n" + readSmall(r, path.Join(a.Backend, entry))
	}
	lower := strings.ToLower(hints)

	addDB := func(kind string) {
		if !slices.Contains(drivers.kinds, kind) {
			drivers.kinds = append(drivers.kinds, kind)
		}
	}
	if hasAnyDep(pkg, "mysql2", "mysql") {
		addDB("mysql")
	}
	if hasAnyDep(pkg, "pg", "postgres", "@prisma/client") && (hasAnyDep(pkg, "pg", "postgres") || strings.Contains(lower, "postgresql")) {
		addDB("postgresql")
	}
	if hasAnyDep(pkg, "sqlite3", "better-sqlite3", "sql.js") || strings.Contains(lower, "node:sqlite") || strings.Contains(lower, "sqlite_path") {
		addDB("sqlite")
	}
	p.Redis = hasAnyDep(pkg, "redis", "ioredis") || strings.Contains(lower, "redis_url") || strings.Contains(lower, "redis_host")
	return hints
}
