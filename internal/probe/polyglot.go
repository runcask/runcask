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
payload = json.loads(sys.stdin.read())
conn = sqlite3.connect(payload["db"])
try:
    for idx, item in enumerate(payload["scripts"], start=1):
        try:
            conn.executescript(item["text"])
        except Exception as exc:
            print(f"ERROR {idx} {exc}", flush=True)
            sys.exit(1)
    conn.commit()
    cur = conn.execute("SELECT name FROM sqlite_master WHERE type IN ('table','view') AND name NOT LIKE 'sqlite_%' ORDER BY name")
    for (name,) in cur.fetchall():
        print("TABLE " + base64.b64encode(name.encode("utf-8")).decode("ascii"), flush=True)
finally:
    conn.close()
`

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

	pyExe := jvm.FindPython(filepath.Dir(i.cfg.Bundle))
	if pyExe != "" {
		type scriptItem struct {
			Name string `json:"name"`
			Text string `json:"text"`
		}
		payload := struct {
			DB      string       `json:"db"`
			Scripts []scriptItem `json:"scripts"`
		}{DB: dbPath}
		for _, f := range files {
			payload.Scripts = append(payload.Scripts, scriptItem{Name: f.Name, Text: f.Text})
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		cmd := i.command(i.ctx, pyExe, "-I", "-c", pySQLiteInitScript)
		cmd.Env = append(cmd.Env, "PYTHONIOENCODING=utf-8")
		if runtime.GOOS == "windows" {
			cmd.Env = replacePathEnv(cmd.Env, filepath.Dir(pyExe))
		}
		cmd.Stdin = bytes.NewReader(raw)
		out, err := cmd.CombinedOutput()
		if i.ctx.Err() != nil {
			return nil, i.ctx.Err()
		}
		if err != nil {
			n := 0
			var rest string
			if _, rest, ok := strings.Cut(strings.TrimSpace(string(out)), "ERROR "); ok {
				if sp := strings.IndexByte(rest, ' '); sp > 0 {
					n, _ = strconv.Atoi(rest[:sp])
					rest = strings.TrimSpace(rest[sp+1:])
				}
			}
			if n > 0 && n <= len(files) {
				return nil, fmt.Errorf("SQLITE 第 %d 段 %s 执行失败（%s），请核对 SQLite 语法和顺序", n, files[n-1].Name, rest)
			}
			return nil, fmt.Errorf("SQLITE 初始化失败，请检查 Python sqlite3 支持和脚本语法")
		}
		var tables []string
		for _, line := range strings.Split(string(out), "\n") {
			if s, ok := strings.CutPrefix(strings.TrimSpace(line), "TABLE "); ok {
				if b, e := base64.StdEncoding.DecodeString(s); e == nil {
					tables = append(tables, string(b))
				}
			}
		}
		return tables, nil
	}

	// Fallback to system sqlite3 CLI when Python is unavailable.
	sqliteBin := "sqlite3"
	if runtime.GOOS == "windows" {
		sqliteBin = "sqlite3.exe"
	}
	cli, err := exec.LookPath(sqliteBin)
	if err != nil {
		return nil, errors.New("SQLITE 执行初始化脚本需要本机 Python 3 或 sqlite3 命令行工具")
	}
	for idx, f := range files {
		cmd := i.command(i.ctx, cli, "-bail", dbPath)
		cmd.Stdin = strings.NewReader(f.Text + "\n")
		if out, e := cmd.CombinedOutput(); e != nil {
			if i.ctx.Err() != nil {
				return nil, i.ctx.Err()
			}
			return nil, fmt.Errorf("SQLITE 第 %d 段 %s 执行失败：%s", idx+1, f.Name, strings.TrimSpace(string(out)))
		}
	}
	out, err := i.command(i.ctx, cli, dbPath, "SELECT name FROM sqlite_master WHERE type IN ('table','view') AND name NOT LIKE 'sqlite_%' ORDER BY name;").Output()
	if err != nil {
		return nil, nil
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

	runPSQL := func(user, pass, dbName, sqlText string) (string, error) {
		ctx, cancel := context.WithTimeout(i.ctx, 30*time.Second)
		defer cancel()
		cmd := i.pgCommand(ctx, "psql", "-h", "127.0.0.1", "-p", strconv.Itoa(i.port), "-U", user, "-d", dbName, "-v", "ON_ERROR_STOP=1", "-q", "-t", "-A")
		cmd.Env = append(cmd.Env, "PGPASSWORD="+pass)
		cmd.Stdin = strings.NewReader(sqlText + "\n")
		out, e := cmd.CombinedOutput()
		if e != nil {
			return "", fmt.Errorf("%s", strings.TrimSpace(string(out)))
		}
		return strings.TrimSpace(string(out)), nil
	}

	if !migrate {
		// Database name is already strictly validated by detect.ValidDatabase (alphanumeric/_/-).
		dbIdent := `"` + i.project.Database + `"`
		passLit := "'" + strings.ReplaceAll(i.app, "'", "''") + "'"
		bootstrap := fmt.Sprintf("CREATE ROLE p2a LOGIN PASSWORD %s;\nCREATE DATABASE %s OWNER p2a ENCODING 'UTF8';\n", passLit, dbIdent)
		if _, err := runPSQL("postgres", i.master, "postgres", bootstrap); err != nil {
			return nil, fmt.Errorf("POSTGRES 初始化角色和库失败：%v", err)
		}
	}
	for idx, f := range files {
		if _, err := runPSQL("p2a", i.app, i.project.Database, f.Text); err != nil {
			return nil, fmt.Errorf("POSTGRES 第 %d 段 %s 执行失败：%v", idx+1, f.Name, err)
		}
	}
	out, err := runPSQL("p2a", i.app, i.project.Database, "SELECT tablename FROM pg_tables WHERE schemaname = 'public' ORDER BY tablename;")
	if err == nil && out != "" {
		for _, line := range strings.Split(out, "\n") {
			if s := strings.TrimSpace(line); s != "" {
				tables = append(tables, s)
			}
		}
	}
	return tables, nil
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

	finish := build.WatchStartupLog(cmd, i.cfg.LogFile)
	p, err := start(cmd)
	if err != nil {
		return nil, err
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

	finish := build.WatchStartupLog(cmd, i.cfg.LogFile)
	p, err := start(cmd)
	if err != nil {
		return nil, err
	}
	err = i.ready(p, "NODE", 45*time.Second, i.httpReady)
	err = finish(err)
	if err != nil {
		p.stop()
		return nil, err
	}
	return p, nil
}
