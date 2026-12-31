package detect

import (
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	asgiTargetRe   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)*:[A-Za-z_][A-Za-z0-9_]*$`)
	flaskAppRe     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)*(?::[A-Za-z_][A-Za-z0-9_]*)?$`)
	nodeStartCmdRe = regexp.MustCompile(`^node(?:\.exe)?\s+(?:--[a-zA-Z0-9_-]+(?:=[^\s]+)?\s+)*([A-Za-z0-9_./-]+\.(?:c|m)?js)$`)
	fastapiVarRe   = regexp.MustCompile(`(?m)^([A-Za-z_][A-Za-z0-9_]*)[ \t]*(?::[^=\n]+)?=\s*(?:fastapi\.)?FastAPI\s*\(`)
	flaskVarRe     = regexp.MustCompile(`(?m)^([A-Za-z_][A-Za-z0-9_]*)[ \t]*(?::[^=\n]+)?=\s*(?:flask\.)?Flask\s*\(`)
	pyMainGuardRe  = regexp.MustCompile(`(?m)^\s*if\s+__name__\s*==\s*["']__main__["']\s*:`)
)

func isPythonFramework(fw string) bool {
	return slices.Contains([]string{"fastapi", "flask", "django", "python"}, fw)
}

func isNodeFramework(fw string) bool {
	return slices.Contains([]string{"express", "nestjs", "nextjs", "fastify", "node"}, fw)
}

func scriptPath(s string) bool {
	return local(s) && s != "." && !strings.HasPrefix(s, "-") && !strings.Contains(s, "${PORT}") && !strings.ContainsAny(s, "\r\n")
}

func pythonModule(file string) string {
	return strings.TrimSuffix(strings.ReplaceAll(file, "/", "."), ".py")
}

// ValidPolyglotStartFile checks that an entrypoint is either a local relative file path
// or a clean Python module:attr target (e.g. main:app or app.main:app).
func ValidPolyglotStartFile(s string) bool {
	return scriptPath(s) || asgiTargetRe.MatchString(s)
}

// ValidatePolyglotStart strictly enforces the allowed structured command shapes for
// Python and Node.js bundles so tampered manifests cannot smuggle flags like -c or -e.
func ValidatePolyglotStart(tool, framework, startFile string, startArgs []string) error {
	switch tool {
	case "python":
		if !isPythonFramework(framework) || !ValidPolyglotStartFile(startFile) {
			return errors.New("ENTRY Python 启动入口无效")
		}
		if len(startArgs) == 0 {
			if !local(startFile) {
				return errors.New("ENTRY Python 模块目标缺少启动参数")
			}
			return nil
		}
		switch len(startArgs) {
		case 1:
			if startArgs[0] == startFile && local(startFile) {
				return nil
			}
		case 4:
			if framework == "django" && startArgs[0] == startFile && local(startFile) &&
				startArgs[1] == "runserver" && startArgs[2] == "127.0.0.1:${PORT}" && startArgs[3] == "--noreload" {
				return nil
			}
		case 7:
			if framework == "fastapi" && startArgs[0] == "-m" && startArgs[1] == "uvicorn" &&
				startArgs[2] == startFile && asgiTargetRe.MatchString(startFile) &&
				startArgs[3] == "--host" && startArgs[4] == "127.0.0.1" &&
				startArgs[5] == "--port" && startArgs[6] == "${PORT}" {
				return nil
			}
		case 10:
			mod, _, _ := strings.Cut(startArgs[3], ":")
			if framework == "flask" && mod == pythonModule(startFile) && startArgs[0] == "-m" && startArgs[1] == "flask" &&
				startArgs[2] == "--app" && flaskAppRe.MatchString(startArgs[3]) &&
				startArgs[4] == "run" &&
				startArgs[5] == "--host" && startArgs[6] == "127.0.0.1" &&
				startArgs[7] == "--port" && startArgs[8] == "${PORT}" &&
				startArgs[9] == "--no-reload" && local(startFile) {
				return nil
			}
		}
		return errors.New("ENTRY Python 启动参数不受支持或存在安全风险")

	case "node":
		if !isNodeFramework(framework) || !scriptPath(startFile) {
			return errors.New("ENTRY Node.js 启动入口必须是相对路径且与框架匹配")
		}
		if len(startArgs) == 0 {
			return nil
		}
		switch len(startArgs) {
		case 1:
			if startArgs[0] == startFile {
				return nil
			}
		case 6:
			if framework == "nextjs" && startArgs[0] == startFile &&
				startArgs[1] == "start" &&
				startArgs[2] == "-H" && startArgs[3] == "127.0.0.1" &&
				startArgs[4] == "-p" && startArgs[5] == "${PORT}" {
				return nil
			}
		}
		return errors.New("ENTRY Node.js 启动参数不受支持或存在安全风险")

	default:
		return errors.New("ENTRY 不支持的非 Java 运行类型")
	}
}

func stripHashComments(s string) string {
	var b strings.Builder
	for _, line := range strings.Split(s, "\n") {
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = line[:idx]
		}
		// Indentation distinguishes an importable global from a factory local.
		if strings.TrimSpace(line) != "" {
			b.WriteString(strings.TrimRight(line, " \t\r"))
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func hasPyPackage(reqClean, pyprojectClean, pkg string) bool {
	re := regexp.MustCompile(`(?im)(?:^|["'])\s*` + regexp.QuoteMeta(pkg) + `(?:\s*(?:\[|[=<>!~;,\s"']|$))`)
	return re.MatchString(reqClean) || re.MatchString(pyprojectClean)
}

func hasPyImport(codeClean, mod string) bool {
	re := regexp.MustCompile(`(?m)^\s*(?:from\s+` + regexp.QuoteMeta(mod) + `(?:\.|\b)|import\s+` + regexp.QuoteMeta(mod) + `(?:\.|\b))`)
	return re.MatchString(codeClean)
}

// NodePackage is the package.json subset shared by detection and staging.
type NodePackage struct {
	Name                 string            `json:"name"`
	Main                 string            `json:"main"`
	Type                 string            `json:"type"`
	Scripts              map[string]string `json:"scripts"`
	Dependencies         map[string]string `json:"dependencies"`
	DevDependencies      map[string]string `json:"devDependencies"`
	OptionalDependencies map[string]string `json:"optionalDependencies"`
	PeerDependencies     map[string]string `json:"peerDependencies"`
	Workspaces           json.RawMessage   `json:"workspaces"`
}

// HasDependencies also covers workspaces resolved by the package manager
// when the root package has no direct dependencies.
func (pkg NodePackage) HasDependencies() bool {
	if len(pkg.Dependencies)+len(pkg.DevDependencies)+len(pkg.OptionalDependencies)+len(pkg.PeerDependencies) > 0 {
		return true
	}
	var paths []string
	if json.Unmarshal(pkg.Workspaces, &paths) == nil {
		return len(paths) > 0
	}
	var ws struct{ Packages []string }
	return json.Unmarshal(pkg.Workspaces, &ws) == nil && len(ws.Packages) > 0
}

func readNodePackage(r *os.Root, dir string) (NodePackage, bool) {
	var pkg NodePackage
	raw := readSmall(r, path.Join(dir, "package.json"))
	if raw == "" || json.Unmarshal([]byte(raw), &pkg) != nil {
		return pkg, false
	}
	pkg.Main = strings.TrimPrefix(strings.TrimSpace(pkg.Main), "./")
	return pkg, true
}

func hasAnyDep(pkg NodePackage, names ...string) bool {
	for _, n := range names {
		if pkg.Dependencies[n] != "" || pkg.DevDependencies[n] != "" {
			return true
		}
	}
	return false
}

var pythonEntryCandidates = []string{
	"manage.py", "main.py", "app.py", "server.py",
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
	// A frontend package.json can share the root with a Python HTTP backend.
	if !has(r, path.Join(dir, "package.json")) {
		return true
	}
	code := stripHashComments(readSmall(r, path.Join(dir, entry)))
	return hasPyImport(code, "http.server") || hasPyImport(code, "flask") || hasPyImport(code, "fastapi") || hasPyImport(code, "django")
}

var nodeEntryCandidates = []string{
	"server.js", "server.mjs", "server.cjs",
	"app.js", "app.mjs", "app.cjs",
	"index.js", "index.mjs", "index.cjs",
	"src/server.js", "src/index.js", "src/app.js",
	"dist/main.js", "dist/server.js", "dist/index.js",
}

// Use an explicit root entry even when the file has a nonstandard name.
func moduleTool(r *os.Root, dir, module string) string {
	if module == "" || !local(module) || !has(r, path.Join(dir, module)) {
		return ""
	}
	switch strings.ToLower(path.Ext(module)) {
	case ".py":
		return "python"
	case ".js", ".mjs", ".cjs":
		if has(r, path.Join(dir, "package.json")) {
			return "node"
		}
	}
	return ""
}

func nodeStartFile(command string) string {
	if m := nodeStartCmdRe.FindStringSubmatch(strings.TrimSpace(command)); m != nil {
		if name := strings.TrimPrefix(m[1], "./"); local(name) {
			return name
		}
	}
	return ""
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
	// A concrete Node server can build its own client assets with Vite.
	if start := nodeStartFile(pkg.Scripts["start"]); start != "" && has(r, path.Join(dir, start)) {
		return true
	}
	// Pure static frontend build projects must NOT be mistaken for Node.js backends.
	isStaticFrontend := hasAnyDep(pkg, "vite", "react-scripts", "@vue/cli-service", "@angular/cli", "parcel", "astro") ||
		has(r, path.Join(dir, "index.html")) && (pkg.Scripts["build"] != "" || pkg.Scripts["build:prod"] != "")
	if isStaticFrontend {
		return false
	}
	if nodeStartFile(pkg.Scripts["start"]) != "" {
		return true
	}
	if pkg.Main != "" && local(pkg.Main) && has(r, path.Join(dir, pkg.Main)) {
		ext := strings.ToLower(path.Ext(pkg.Main))
		if ext == ".js" || ext == ".mjs" || ext == ".cjs" {
			return true
		}
	}
	for _, cand := range nodeEntryCandidates {
		if has(r, path.Join(dir, cand)) {
			return true
		}
	}
	return false
}

func detectPython(root string, r *os.Root, p *Project, o Choices, drivers *driverHints) string {
	a := p.Adapt
	p.Name = filepath.Base(root)
	p.Module = a.Backend
	if p.Module == "" {
		p.Module = "."
	}

	reqTxt := readSmall(r, path.Join(a.Backend, "requirements.txt"))
	pyproject := readSmall(r, path.Join(a.Backend, "pyproject.toml"))
	reqClean := stripHashComments(reqTxt)
	pyprojectClean := stripHashComments(pyproject)
	if m := regexp.MustCompile(`(?m)^\s*name\s*=\s*["']([^"']+)["']`).FindStringSubmatch(pyprojectClean); m != nil && strings.TrimSpace(m[1]) != "" {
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
	entryClean := stripHashComments(entryCode)
	hints := reqClean + "\n" + pyprojectClean + "\n" + entryClean
	lower := strings.ToLower(hints)

	// Determine framework without matching comments.
	fw := o.Framework
	if fw == "" {
		switch {
		case path.Base(entry) == "manage.py" || hasPyPackage(reqClean, pyprojectClean, "django") || hasPyImport(entryClean, "django"):
			fw = "django"
		case hasPyPackage(reqClean, pyprojectClean, "fastapi") || hasPyImport(entryClean, "fastapi") || fastapiVarRe.MatchString(entryClean):
			fw = "fastapi"
		case hasPyPackage(reqClean, pyprojectClean, "flask") || hasPyImport(entryClean, "flask") || flaskVarRe.MatchString(entryClean):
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
	modName := pythonModule(entry)
	switch fw {
	case "django":
		a.StartFile = entry
		a.StartArgs = []string{entry, "runserver", "127.0.0.1:${PORT}", "--noreload"}
	case "fastapi":
		if m := fastapiVarRe.FindStringSubmatch(entryClean); m != nil {
			target := modName + ":" + m[1]
			a.StartFile = target
			a.StartArgs = []string{"-m", "uvicorn", target, "--host", "127.0.0.1", "--port", "${PORT}"}
		} else if pyMainGuardRe.MatchString(entryClean) {
			a.StartFile = entry
			a.StartArgs = []string{entry}
		} else {
			target := modName + ":app"
			a.StartFile = target
			a.StartArgs = []string{"-m", "uvicorn", target, "--host", "127.0.0.1", "--port", "${PORT}"}
		}
	case "flask":
		if pyMainGuardRe.MatchString(entryClean) && !flaskVarRe.MatchString(entryClean) {
			a.StartFile = entry
			a.StartArgs = []string{entry}
		} else {
			target := modName
			if m := flaskVarRe.FindStringSubmatch(entryClean); m != nil {
				target = modName + ":" + m[1]
			}
			a.StartFile = entry
			a.StartArgs = []string{"-m", "flask", "--app", target, "run", "--host", "127.0.0.1", "--port", "${PORT}", "--no-reload"}
		}
	default:
		a.StartFile = entry
		a.StartArgs = []string{entry}
	}

	if err := ValidatePolyglotStart(a.Tool, fw, a.StartFile, a.StartArgs); err != nil {
		p.fail("ENTRY", entry, "请核对 Python 启动文件和模块名，导入路径各段需符合 Python 模块命名规则")
		return hints
	}

	if strings.TrimSpace(reqClean) == "" && (fw != "python" || strings.TrimSpace(pyprojectClean) != "" || has(r, path.Join(a.Backend, "Pipfile"))) {
		p.warn("PYTHON_DEPS", a.Backend, "只会按 requirements.txt 安装依赖。请先导出所需依赖，否则接收方需自行安装。")
	} else if fw == "fastapi" && len(a.StartArgs) > 1 && !hasPyPackage(reqClean, "", "uvicorn") && !strings.Contains(strings.ToLower(reqClean), "fastapi[standard]") {
		p.warn("PYTHON_UVICORN", a.Backend, "启动需要 Uvicorn，请确认 requirements.txt 包含 uvicorn 或提供它的依赖。")
	}

	// Database & cache hints from comment-stripped requirements / pyproject / entrypoint.
	addDB := func(kind string) {
		if !slices.Contains(drivers.kinds, kind) {
			drivers.kinds = append(drivers.kinds, kind)
		}
	}
	if hasPyPackage(reqClean, pyprojectClean, "pymysql") || hasPyPackage(reqClean, pyprojectClean, "mysqlclient") || hasPyPackage(reqClean, pyprojectClean, "mysql-connector-python") || hasPyPackage(reqClean, pyprojectClean, "aiomysql") || hasPyImport(entryClean, "pymysql") || hasPyImport(entryClean, "MySQLdb") {
		addDB("mysql")
	}
	if hasPyPackage(reqClean, pyprojectClean, "psycopg") || hasPyPackage(reqClean, pyprojectClean, "psycopg2") || hasPyPackage(reqClean, pyprojectClean, "psycopg2-binary") || hasPyPackage(reqClean, pyprojectClean, "asyncpg") || hasPyImport(entryClean, "psycopg") || hasPyImport(entryClean, "psycopg2") || hasPyImport(entryClean, "asyncpg") || hasPyPackage(reqClean, pyprojectClean, "pg8000") || hasPyImport(entryClean, "pg8000") {
		addDB("postgresql")
	}
	if hasPyImport(entryClean, "sqlite3") || hasPyImport(entryClean, "aiosqlite") || hasPyPackage(reqClean, pyprojectClean, "aiosqlite") || strings.Contains(lower, "sqlite:///") {
		addDB("sqlite")
	}
	p.Redis = hasPyPackage(reqClean, pyprojectClean, "redis") || hasPyPackage(reqClean, pyprojectClean, "aioredis") || hasPyImport(entryClean, "redis") || strings.Contains(lower, "redis_url") || strings.Contains(lower, "redis_host")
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
	hasDeps := pkg.HasDependencies()
	var managers []string
	for _, entry := range [][2]string{{"npm-shrinkwrap.json", "npm"}, {"package-lock.json", "npm"}, {"pnpm-lock.yaml", "pnpm"}, {"yarn.lock", "yarn"}} {
		if has(r, path.Join(a.Backend, entry[0])) && !slices.Contains(managers, entry[1]) {
			managers = append(managers, entry[1])
		}
	}
	if len(managers) == 1 {
		a.NodeManager = managers[0]
	} else if len(managers) > 1 {
		p.fail("LOCK", a.Backend, "Node.js 后端同时使用多个包管理器的锁文件，请只保留 npm、pnpm 或 Yarn 中的一种")
		return ""
	} else if hasDeps {
		a.NodeManager = "npm"
		p.warn("NODE_LOCK", a.Backend, "未找到 npm 锁文件，构建将使用 npm install（建议生成锁文件确保离线可复现）")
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
		if a.NodeManager == "" {
			a.NodeManager = "npm"
		}
	}

	// Resolve entrypoint cleanly without shell interpolation.
	entry := o.Module
	if entry != "" {
		if !local(entry) {
			p.fail("MODULE", entry, "Node.js 启动入口必须是后端目录内的相对路径")
			return ""
		}
	} else if fw == "nextjs" {
		if a.NodeBuild == "" {
			p.fail("NEXT_BUILD", a.Backend, "Next.js 的生产启动需要 scripts.build。请添加 next build 构建脚本后重试。")
			return ""
		}
		entry = "node_modules/next/dist/bin/next"
	} else if start := nodeStartFile(pkg.Scripts["start"]); start != "" {
		entry = start
		if len(strings.Fields(pkg.Scripts["start"])) > 2 {
			p.warn("NODE_FLAGS", entry, "将直接启动入口脚本，scripts.start 中的 Node.js 选项不会随包传递，请核对运行要求。")
		}
	} else if fw == "nestjs" && a.NodeBuild != "" {
		entry = "dist/main.js"
	} else if pkg.Main != "" && local(pkg.Main) && (a.NodeBuild != "" || has(r, path.Join(a.Backend, pkg.Main))) {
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

	if err := ValidatePolyglotStart(a.Tool, fw, a.StartFile, a.StartArgs); err != nil {
		p.fail("ENTRY", entry, "请核对 Node.js 启动文件名和框架")
		return ""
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
