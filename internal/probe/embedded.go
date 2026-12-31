package probe

import (
	"archive/zip"
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	byteorder "encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runcask/internal/detect"
	"runcask/internal/jvm"
	"regexp"
	"strconv"
	"strings"
)

//go:embed bridge/JdbcInit.class
var jdbcHelper []byte

func (i *instance) connection() (string, string) {
	switch i.project.DBKind {
	case "postgresql":
		return "jdbc:postgresql://" + local(i.port) + "/" + i.project.Database, i.app
	case "h2":
		return "jdbc:h2:file:./data/embedded", i.app
	case "sqlite":
		return "jdbc:sqlite:./data/embedded.sqlite", ""
	}
	return "jdbc:mysql://" + local(i.port) + "/" + i.project.Database + "?characterEncoding=utf8&useSSL=false&allowPublicKeyRetrieval=true&serverTimezone=Asia/Shanghai", i.app
}
func driverPath(dir, kind string) string {
	var jars []string
	for _, v := range jvm.Drivers(kind) {
		jars = append(jars, filepath.Join(dir, v.Name))
	}
	return strings.Join(jars, string(os.PathListSeparator))
}
func TrialEmbedded(ctx context.Context, c Config, p detect.SQLPreview, files []detect.SQLFile) ([]string, error) {
	dir, e := os.MkdirTemp("", "p2a-jdbc-")
	if e != nil {
		return nil, e
	}
	defer os.RemoveAll(dir)
	if p.Tool == "python" || p.Tool == "node" {
		i := instance{ctx: ctx, dir: dir, cfg: c, app: random(), master: random(), project: detect.Project{DBKind: p.DBKind, Database: p.Database, Adapt: &detect.Plan{Tool: p.Tool}}}
		return i.initNativeDB(files, false)
	}
	c.JavaHome = jvm.Home(p.JVM, c.JavaHome)
	i := instance{ctx: ctx, dir: dir, cfg: c, app: random(), master: random(), project: detect.Project{DBKind: p.DBKind, Database: p.Database}}
	return i.initEmbedded(jvm.Portable(), files, false)
}
func (i *instance) initEmbedded(jars string, files []detect.SQLFile, migrate bool) (tables []string, err error) {

	kind := i.project.DBKind
	if !i.project.UsesJDBC() {
		return nil, errors.New("JDBC 数据库类型错误")
	}
	if e := jvm.CheckDrivers(jars, kind); e != nil {
		return nil, e
	}
	if !migrate {
		if e := os.Mkdir(filepath.Join(i.dir, "data"), 0700); e != nil {
			return nil, e
		}
	}
	if i.project.PostgreSQL() {
		if i.port == 0 {
			ports, e := reservePorts(1)
			if e != nil {
				return nil, e
			}
			i.port = ports[0]
		}
		if !migrate {
			if e := i.initPG(); e != nil {
				return nil, e
			}
		}
		db, e := i.startPG()
		if e != nil {
			return nil, e
		}
		defer func() { err = errors.Join(err, i.stopPG(db)) }()
	}
	tmp, e := os.MkdirTemp(i.dir, ".seed-")
	if e != nil {
		return nil, e
	}
	defer os.RemoveAll(tmp)
	if e = os.WriteFile(filepath.Join(tmp, "JdbcInit.class"), jdbcHelper, 0600); e != nil {
		return nil, e
	}
	url, _ := i.connection()
	cmd := i.command(i.ctx, binary(i.cfg.JavaHome, "java"), "-Djava.io.tmpdir="+tmp, "-Duser.home="+tmp, "-cp", tmp+string(os.PathListSeparator)+driverPath(jars, kind), "JdbcInit", url)
	var in bytes.Buffer
	byteorder.Write(&in, byteorder.BigEndian, uint16(len(i.app)))
	in.WriteString(i.app)
	if i.project.PostgreSQL() {
		master := i.master
		if migrate {
			master = ""
		}
		byteorder.Write(&in, byteorder.BigEndian, uint16(len(master)))
		in.WriteString(master)
	}
	byteorder.Write(&in, byteorder.BigEndian, uint32(len(files)))
	for _, f := range files {
		byteorder.Write(&in, byteorder.BigEndian, uint32(len(f.Text)))
		in.WriteString(f.Text)
	}
	cmd.Stdin = &in
	out, e := cmd.Output()
	if i.ctx.Err() != nil {
		return nil, i.ctx.Err()
	}
	if e != nil {
		n := 0
		var code int
		var state, detail string
		if count, _ := fmt.Sscanf(string(out), "ERROR %d %s %d", &n, &state, &code); count == 3 && regexp.MustCompile(`^(NONE|[A-Z0-9]{5})$`).MatchString(state) {
			detail = fmt.Sprintf("（SQLState %s，错误码 %d）", state, code)
		}
		if n > 0 && n <= len(files) {
			return nil, fmt.Errorf("JDBC 第 %d 段 %s 执行失败%s，请核对 %s 方言和顺序", n, files[n-1].Name, detail, kind)
		}
		return nil, errors.New("JDBC 初始化失败" + detail + "，请检查 Java 版本和驱动")
	}
	for _, line := range strings.Split(string(out), "\n") {
		if s, ok := strings.CutPrefix(strings.TrimSpace(line), "TABLE "); ok {
			b, e := base64.StdEncoding.DecodeString(s)
			if e == nil {
				tables = append(tables, string(b))
			}
		}
	}
	return tables, nil
}
func (i *instance) initBundleDB() error {
	var files []detect.SQLFile
	for n, name := range i.project.Scripts {
		b, e := os.ReadFile(filepath.Join(i.cfg.Bundle, "sql", fmt.Sprintf("%04d.sql", n+1)))
		if e != nil {
			return e
		}
		files = append(files, detect.SQLFile{Name: name, Text: string(b)})
	}
	_, e := i.initEmbedded(filepath.Join(i.cfg.Bundle, "jdbc"), files, false)
	return e
}
func (i *instance) launchArgs() ([]string, error) {
	jar := filepath.Join(i.cfg.Bundle, "app.jar")
	heap := 384
	if a := i.project.Adapt; a != nil && a.HeapMB != 0 {
		if a.HeapMB < 128 || a.HeapMB > 16384 {
			return nil, errors.New("Java 堆上限无效")
		}
		heap = a.HeapMB
	}
	args := []string{"-Dserver.address=127.0.0.1", "-Dserver.port=" + strconv.Itoa(i.web), "-Duser.home=" + i.dir, "-Djava.io.tmpdir=" + i.dir, "-Djava.awt.headless=true", fmt.Sprintf("-Xmx%dm", heap)}
	if !i.project.UsesJDBC() {
		return append(args, "-jar", jar), nil
	}
	z, e := zip.OpenReader(jar)
	if e != nil {
		return nil, e
	}
	defer z.Close()
	prefix := map[string]string{"h2": "h2-", "sqlite": "sqlite-jdbc-", "postgresql": "postgresql-"}[i.project.DBKind]
	driverClass := map[string]string{"h2": "org/h2/Driver.class", "sqlite": "org/sqlite/JDBC.class", "postgresql": "org/postgresql/Driver.class"}[i.project.DBKind]
	for _, f := range z.File {
		if driverClass != "" && f.Name == driverClass {
			return append(args, "-jar", jar), nil
		}
		if prefix != "" && (strings.HasPrefix(f.Name, "BOOT-INF/lib/"+prefix) || strings.HasPrefix(f.Name, "WEB-INF/lib/"+prefix)) && strings.HasSuffix(f.Name, ".jar") {
			v := strings.TrimPrefix(filepath.Base(f.Name), prefix)
			if len(v) > 0 && v[0] >= '0' && v[0] <= '9' {
				return append(args, "-jar", jar), nil
			}
		}
	}
	f, e := z.Open("META-INF/MANIFEST.MF")
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 1<<20))
	if e != nil {
		return nil, e
	}
	raw := strings.ReplaceAll(strings.ReplaceAll(string(b), "\r", ""), "\n ", "")
	m := regexp.MustCompile(`(?m)^Main-Class: +([a-zA-Z_$][a-zA-Z0-9_.$]*)[ \t]*$`).FindStringSubmatch(raw)
	if len(m) != 2 {
		return nil, errors.New("JAR 启动类无效")
	}
	cp := driverPath(filepath.Join(i.cfg.Bundle, "jdbc"), i.project.DBKind) + string(os.PathListSeparator) + jar
	return append(args, "-cp", cp, m[1]), nil
}
