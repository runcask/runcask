package probe

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runcask/internal/build"
	"runcask/internal/detect"
	"runcask/internal/jvm"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const pySQLiteInitScript = `import base64, json, sqlite3, sys
payload = json.loads(sys.stdin.buffer.read().decode('utf-8'))
conn = sqlite3.connect(payload["db"])
try:
    for idx, item in enumerate(payload["scripts"], start=1):
        try:
            conn.executescript(item["text"])
        except sqlite3.Error:
            print(f"ERROR {idx}", flush=True)
            sys.exit(1)
    conn.commit()
    cur = conn.execute("SELECT name FROM sqlite_master WHERE type IN ('table','view') AND name NOT LIKE 'sqlite_%' ORDER BY name LIMIT 200")
    for (name,) in cur:
        print("TABLE " + base64.b64encode(name.encode("utf-8")).decode("ascii"), flush=True)
finally:
    conn.close()
`

// An unavailable built-in module is the only case in which it is safe to
// try another interpreter. Never replay SQL after opening a database.
const nodeSQLiteInitScript = `
let DatabaseSync
try { ({ DatabaseSync } = require('node:sqlite')) } catch { process.exit(78) }
if (!DatabaseSync) process.exit(78)
const input = JSON.parse(require('node:fs').readFileSync(0, 'utf8'))
const db = new DatabaseSync(input.db)
try {
    for (const [index, item] of input.scripts.entries()) {
        try { db.exec(item.text) } catch {
            console.log("ERROR " + (index + 1))
            process.exitCode = 1
            break
        }
    }
    if (!process.exitCode) {
        const sql = "SELECT name FROM sqlite_master WHERE type IN ('table','view') AND name NOT LIKE 'sqlite_%' ORDER BY name LIMIT 200"
        for (const row of db.prepare(sql).all()) console.log("TABLE " + Buffer.from(row.name).toString('base64'))
    }
} finally { db.close() }
`

func sqliteScriptError(files []detect.SQLFile, index int) error {
	if index > 0 && index <= len(files) {
		return fmt.Errorf("SQLITE 第 %d 段 %s 执行失败，请核对 SQLite 语法和顺序", index, files[index-1].Name)
	}
	return errors.New("SQLITE 初始化失败，请检查 SQLite 支持和脚本语法")
}

func (i *instance) sqliteHelper(cmd *exec.Cmd, raw []byte, files []detect.SQLFile) ([]string, error) {
	cmd.Env = replacePathEnv(cmd.Env, filepath.Dir(cmd.Path))
	cmd.Stdin = bytes.NewReader(raw)
	out, err := cmd.Output()
	if i.ctx.Err() != nil {
		return nil, i.ctx.Err()
	}
	if err != nil {
		if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 78 && cmd.Args[1] == "-e" {
			return nil, errNoNodeSQLite
		}
		n := 0
		if value, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "ERROR "); ok {
			n, _ = strconv.Atoi(value)
		}
		return nil, sqliteScriptError(files, n)
	}
	var tables []string
	for _, line := range strings.Split(string(out), "\n") {
		if s, ok := strings.CutPrefix(strings.TrimSpace(line), "TABLE "); ok {
			b, e := base64.StdEncoding.DecodeString(s)
			if e != nil {
				return nil, errors.New("SQLITE 无法读取表名")
			}
			tables = append(tables, string(b))
		}
	}
	return tables, nil
}

var errNoNodeSQLite = errors.New("Node.js 未提供内置 SQLite 模块")

func (i *instance) initNativeSQLite(files []detect.SQLFile, migrate bool) ([]string, error) {
	dataDir := filepath.Join(i.dir, "data")
	if !migrate {
		if err := os.MkdirAll(dataDir, 0700); err != nil {
			return nil, err
		}
	}
	dbPath := filepath.Join(dataDir, "embedded.sqlite")
	if len(files) == 0 {
		if !migrate {
			if _, err := os.Stat(dbPath); os.IsNotExist(err) {
				if err := os.WriteFile(dbPath, nil, 0600); err != nil {
					return nil, err
				}
			}
		}
		return nil, nil
	}

	payload := struct {
		DB      string              `json:"db"`
		Scripts []map[string]string `json:"scripts"`
	}{DB: dbPath}
	for _, file := range files {
		payload.Scripts = append(payload.Scripts, map[string]string{"text": file.Text})
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	base := filepath.Dir(i.cfg.Bundle)
	if i.project.IsNode() {
		if node := jvm.FindNode(base); node != "" {
			tables, err := i.sqliteHelper(i.command(i.ctx, node, "-e", nodeSQLiteInitScript), raw, files)
			if !errors.Is(err, errNoNodeSQLite) {
				return tables, err
			}
		}
	}
	if pyExe := jvm.FindPython(base); pyExe != "" {
		return i.sqliteHelper(i.command(i.ctx, pyExe, "-I", "-c", pySQLiteInitScript), raw, files)
	}

	// Fallback to system sqlite3 CLI when Python is unavailable.
	sqliteBin := "sqlite3"
	if runtime.GOOS == "windows" {
		sqliteBin = "sqlite3.exe"
	}
	cli, err := exec.LookPath(sqliteBin)
	if err != nil {
		return nil, errors.New("SQLITE 执行初始化脚本需要带内置 SQLite 的 Node.js、Python 3 或 sqlite3 命令行工具")
	}
	for idx, f := range files {
		cmd := i.command(i.ctx, cli, "-bail", dbPath)
		cmd.Stdin = strings.NewReader(f.Text + "\n")
		if e := cmd.Run(); e != nil {
			if i.ctx.Err() != nil {
				return nil, i.ctx.Err()
			}
			return nil, sqliteScriptError(files, idx+1)
		}
	}
	out, err := i.command(i.ctx, cli, dbPath, "SELECT name FROM sqlite_master WHERE type IN ('table','view') AND name NOT LIKE 'sqlite_%' ORDER BY name LIMIT 200;").Output()
	if i.ctx.Err() != nil {
		return nil, i.ctx.Err()
	}
	if err != nil {
		return nil, errors.New("SQLITE 无法查询已导入的表")
	}
	var tables []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if s := strings.TrimSpace(line); s != "" {
			tables = append(tables, s)
		}
	}
	return tables, nil
}

func (i *instance) initNativePostgres(files []detect.SQLFile, migrate bool) (tables []string, err error) {
	if !detect.ValidDatabase(i.project.Database) {
		return nil, errors.New("POSTGRES 无效数据库名")
	}
	if !migrate {
		if err := os.MkdirAll(filepath.Join(i.dir, "data"), 0700); err != nil {
			return nil, err
		}
	}
	if i.port == 0 {
		ps, err := reservePorts(1)
		if err != nil {
			return nil, err
		}
		i.port = ps[0]
	}
	if !migrate {
		if err := i.initPG(); err != nil {
			return nil, err
		}
	}
	db, err := i.startPG()
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, i.stopPG(db)) }()

	if !migrate {
		err = i.withPG("postgres", i.master, "postgres", func(p pgSession) error {
			// CREATE DATABASE must run outside a transaction, in its own query.
			if _, e := p.query("CREATE ROLE p2a LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD '"+strings.ReplaceAll(i.app, "'", "''")+"'", false); e != nil {
				return e
			}
			_, e := p.query("CREATE DATABASE \""+i.project.Database+"\" OWNER p2a ENCODING 'UTF8'", false)
			return e
		})
		if err != nil {
			return nil, fmt.Errorf("POSTGRES 初始化角色和库失败：%w", err)
		}
	}
	err = i.withPG("p2a", i.app, i.project.Database, func(p pgSession) error {
		for idx, f := range files {
			if _, e := p.query(f.Text, false); e != nil {
				return fmt.Errorf("POSTGRES 第 %d 段 %s 执行失败：%w", idx+1, f.Name, e)
			}
		}
		var e error
		tables, e = p.query("SELECT tablename FROM pg_tables WHERE schemaname = 'public' ORDER BY tablename LIMIT 200", true)
		return e
	})
	return tables, err
}

func (i *instance) initNativeDB(files []detect.SQLFile, migrate bool) ([]string, error) {
	switch i.project.DBKind {
	case "sqlite":
		return i.initNativeSQLite(files, migrate)
	case "postgresql":
		return i.initNativePostgres(files, migrate)
	default:
		return nil, fmt.Errorf("DATABASE 不支持的原生数据库初始化类型 %s", i.project.DBKind)
	}
}

func (i *instance) initNativeBundleDB() error {
	var files []detect.SQLFile
	for n, name := range i.project.Scripts {
		b, e := os.ReadFile(filepath.Join(i.cfg.Bundle, "sql", fmt.Sprintf("%04d.sql", n+1)))
		if e != nil {
			return e
		}
		files = append(files, detect.SQLFile{Name: name, Text: string(b)})
	}
	_, e := i.initNativeDB(files, false)
	return e
}

func replacePathEnv(env []string, extraDir string) []string {
	if extraDir == "" {
		return env
	}
	for idx, entry := range env {
		if strings.HasPrefix(strings.ToUpper(entry), "PATH=") {
			env[idx] = "PATH=" + extraDir + string(os.PathListSeparator) + entry[5:]
			return env
		}
	}
	return append(env, "PATH="+extraDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func (i *instance) polyglotEnv() []string {
	port := strconv.Itoa(i.web)
	dataDir := filepath.Join(i.dir, "data")
	uploadDir := filepath.Join(i.dir, "uploads")
	_ = os.MkdirAll(uploadDir, 0700)

	env := []string{
		"PORT=" + port,
		"HOST=127.0.0.1",
		"RUNCASK_PORT=" + port,
		"RUNCASK_HOST=127.0.0.1",
		"RUNCASK_DATA_DIR=" + dataDir,
		"RUNCASK_UPLOAD_DIR=" + uploadDir,
	}
	if i.project.Database != "" {
		kind := i.project.DBKind
		if kind == "" {
			kind = "mysql"
		}
		env = append(env, "DB_KIND="+kind, "DB_NAME="+i.project.Database)
		switch kind {
		case "sqlite":
			sqlitePath := filepath.Join(dataDir, "embedded.sqlite")
			env = append(env,
				"SQLITE_PATH="+sqlitePath,
				"DATABASE_URL=sqlite:///"+filepath.ToSlash(sqlitePath),
			)
		case "postgresql":
			u := "postgresql://p2a:" + url.QueryEscape(i.app) + "@127.0.0.1:" + strconv.Itoa(i.port) + "/" + i.project.Database
			env = append(env,
				"DB_HOST=127.0.0.1",
				"DB_PORT="+strconv.Itoa(i.port),
				"DB_USER=p2a",
				"DB_PASSWORD="+i.app,
				"DATABASE_URL="+u,
			)
		case "mysql":
			u := "mysql://p2a:" + url.QueryEscape(i.app) + "@127.0.0.1:" + strconv.Itoa(i.port) + "/" + i.project.Database
			env = append(env,
				"DB_HOST=127.0.0.1",
				"DB_PORT="+strconv.Itoa(i.port),
				"DB_USER=p2a",
				"DB_PASSWORD="+i.app,
				"DATABASE_URL="+u,
			)
		}
	}
	if i.project.Redis {
		env = append(env,
			"REDIS_HOST=127.0.0.1",
			"REDIS_PORT="+strconv.Itoa(i.cachePort),
			"REDIS_PASSWORD="+i.secret,
			"REDIS_URL=redis://:"+url.QueryEscape(i.secret)+"@127.0.0.1:"+strconv.Itoa(i.cachePort)+"/0",
		)
	}
	return env
}

func expandStartArgs(args []string, port string) []string {
	out := make([]string, len(args))
	for idx, a := range args {
		out[idx] = strings.ReplaceAll(a, "${PORT}", port)
	}
	return out
}

func (i *instance) startPython() (*child, error) {
	a := i.project.Adapt
	if a == nil {
		return nil, errors.New("PYTHON 缺少启动配置")
	}
	if err := detect.ValidatePolyglotStart(a.Tool, a.Framework, a.StartFile, a.StartArgs); err != nil {
		return nil, err
	}
	pyExe := jvm.FindPython(filepath.Dir(i.cfg.Bundle))
	if pyExe == "" {
		return nil, errors.New("PYTHON 找不到 Python 3 运行环境，请先安装 Python 3")
	}
	appDir := filepath.Join(i.cfg.Bundle, "python-app")
	args := expandStartArgs(a.StartArgs, strconv.Itoa(i.web))
	if len(args) == 0 {
		args = []string{a.StartFile}
	}
	cmd := i.command(context.Background(), pyExe, args...)
	cmd.Dir = appDir
	pyPath := appDir
	depsDir := filepath.Join(i.cfg.Bundle, "python-deps")
	if st, err := os.Stat(depsDir); err == nil && st.IsDir() {
		pyPath += string(os.PathListSeparator) + depsDir
	}
	cmd.Env = replacePathEnv(cmd.Env, filepath.Dir(pyExe))
	cmd.Env = append(cmd.Env,
		"PYTHONUNBUFFERED=1",
		"PYTHONDONTWRITEBYTECODE=1",
		"PYTHONIOENCODING=utf-8",
		"PYTHONPATH="+pyPath,
		"FLASK_RUN_HOST=127.0.0.1",
		"FLASK_RUN_PORT="+strconv.Itoa(i.web),
	)
	cmd.Env = append(cmd.Env, i.polyglotEnv()...)
	cmd.Env = append(cmd.Env, i.extraEnv...)

	finish := build.WatchRuntimeStartupLog(cmd, i.cfg.LogFile, "PYTHON")
	p, err := start(cmd)
	if err != nil {
		return nil, finish(err)
	}
	err = i.ready(p, "PYTHON", 45*time.Second, i.httpReady)
	err = finish(err)
	if err != nil {
		p.stop()
		return nil, err
	}
	return p, nil
}

func (i *instance) startNode() (*child, error) {
	a := i.project.Adapt
	if a == nil {
		return nil, errors.New("NODE 缺少启动配置")
	}
	if err := detect.ValidatePolyglotStart(a.Tool, a.Framework, a.StartFile, a.StartArgs); err != nil {
		return nil, err
	}
	nodeExe := jvm.FindNode(filepath.Dir(i.cfg.Bundle))
	if nodeExe == "" {
		return nil, errors.New("NODE 找不到 Node.js 运行环境，请先安装 Node.js")
	}
	appDir := filepath.Join(i.cfg.Bundle, "node-app")
	args := expandStartArgs(a.StartArgs, strconv.Itoa(i.web))
	if len(args) == 0 {
		args = []string{a.StartFile}
	}
	cmd := i.command(context.Background(), nodeExe, args...)
	cmd.Dir = appDir
	cmd.Env = replacePathEnv(cmd.Env, filepath.Dir(nodeExe))
	if i.project.Engine() == "nextjs" {
		cmd.Env = append(cmd.Env, "NODE_ENV=production")
	}
	cmd.Env = append(cmd.Env, i.polyglotEnv()...)
	cmd.Env = append(cmd.Env, i.extraEnv...)

	finish := build.WatchRuntimeStartupLog(cmd, i.cfg.LogFile, "NODE")
	p, err := start(cmd)
	if err != nil {
		return nil, finish(err)
	}
	err = i.ready(p, "NODE", 45*time.Second, i.httpReady)
	err = finish(err)
	if err != nil {
		p.stop()
		return nil, err
	}
	return p, nil
}
