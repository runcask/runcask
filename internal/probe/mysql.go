package probe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runcask/internal/build"
	"runcask/internal/detect"
	"runcask/internal/jvm"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func (i *instance) dbSocket() string {
	sock := filepath.Join(i.dir, "m.sock")
	if len(sock) < 102 {
		return sock
	}
	priv := filepath.Join(os.TempDir(), "p2a-"+i.secret[:16]+".sock")
	if len(priv) < 102 {
		return priv
	}
	return "/tmp/p2a-" + i.secret[:16] + ".sock"
}
func (i *instance) cleanupSocket() {
	if runtime.GOOS == "windows" {
		return
	}
	sock := i.dbSocket()
	if filepath.Dir(sock) != i.dir {
		_ = os.Remove(sock)
		_ = os.Remove(sock + ".lock")
	}
}
func (i *instance) dbArgs() []string {
	args := []string{"--no-defaults", "--basedir=" + i.cfg.MySQLHome, "--datadir=" + filepath.Join(i.dir, "data"), "--mysqlx=OFF", "--secure-file-priv=NULL", "--local-infile=OFF", "--bind-address=127.0.0.1", "--port=" + strconv.Itoa(i.port), "--pid-file=" + filepath.Join(i.dir, "db.pid"), "--innodb-buffer-pool-size=64M", "--skip-log-bin"}
	if runtime.GOOS != "windows" {
		args = append(args, "--socket="+i.dbSocket())
	}
	return args
}
func (i *instance) initDB() error {
	// During initialization mysqld does not accept connections. Set the admin secret before any TCP start.
	first, err := i.write("bootstrap.sql", "ALTER USER 'root'@'localhost' IDENTIFIED BY '"+i.master+"';\n")
	if err != nil {
		return err
	}
	defer os.Remove(first)
	ctx, cancel := context.WithTimeout(i.ctx, 75*time.Second)
	defer cancel()
	cmd := i.command(ctx, binary(i.cfg.MySQLHome, "mysqld"), append(i.dbArgs(), "--initialize-insecure", "--init-file="+first)...)
	if b, e := cmd.CombinedOutput(); e != nil {
		return fmt.Errorf("MYSQL_INIT 无法准备独立数据目录 %s", dbCode(b))
	}
	return nil
}

var dbPattern = regexp.MustCompile("MY-[0-9]+|ERROR [0-9]+")

func dbCode(b []byte) string { return strings.Join(dbPattern.FindAllString(string(b), 4), ",") }
func (i *instance) query(ctx context.Context, user, password, stmt string) (string, error) {
	c, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cmd := i.command(c, binary(i.cfg.MySQLHome, "mysql"), "--no-defaults", "--no-login-paths", "--protocol=tcp", "--host=127.0.0.1", "--port="+strconv.Itoa(i.port), "--connect-timeout=2", "--local-infile=0", "--user="+user, "--binary-mode", "--batch", "--raw", "--default-character-set=utf8mb4", "--skip-column-names")
	cmd.Env = append(cmd.Env, "MYSQL_PWD="+password)
	cmd.Stdin = strings.NewReader(stmt + "\n")
	b, e := cmd.CombinedOutput()
	if e != nil {
		line := regexp.MustCompile("at line [0-9]+").Find(b)
		return "", fmt.Errorf("MYSQL_QUERY %s %s", dbCode(b), line)
	}
	return strings.TrimSpace(string(b)), nil
}
func (i *instance) admin(s string) (string, error) { return i.query(i.ctx, "root", i.master, s) }
func (i *instance) startDB() (*child, error) {
	p, e := start(i.command(context.Background(), binary(i.cfg.MySQLHome, "mysqld"), i.dbArgs()...))
	if e != nil {
		return nil, e
	}
	e = i.ready(p, "MYSQL", 40*time.Second, func() bool {
		pid, _ := os.ReadFile(filepath.Join(i.dir, "db.pid"))
		if strings.TrimSpace(string(pid)) != strconv.Itoa(p.cmd.Process.Pid) {
			return false
		}
		result, err := i.admin("SELECT @@datadir;")
		if err != nil {
			return false
		}
		got, err := os.Stat(result)
		if err != nil {
			return false
		}
		want, err := os.Stat(filepath.Join(i.dir, "data"))
		return err == nil && os.SameFile(got, want)
	})
	if e != nil {
		p.stop()
		i.cleanupSocket()
		return nil, e
	}
	return p, nil
}
func (i *instance) shutdownDB(p *child) error {
	defer i.cleanupSocket()
	if !p.alive() {
		return errors.New("MYSQL_EXIT 数据库意外停止")
	}
	defer p.stop()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if _, e := i.query(ctx, "root", i.master, "SHUTDOWN;"); e != nil {
		return e
	}
	select {
	case <-p.done:
		if !p.cmd.ProcessState.Success() {
			return errors.New("MYSQL_STOP 数据库没有正常退出")
		}
		return nil
	case <-time.After(18 * time.Second):
		return errors.New("MYSQL_STOP 停止超时")
	}
}

var importLine = regexp.MustCompile(`(?i)^source\s+([a-zA-Z0-9_.-]+\.sql)\s*;?$`)

// The C2C fixture uses one flat include list. Reject changes instead of guessing migration order.
func seedText(dir string) (string, error) {
	b, e := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if e != nil {
		return "", e
	}
	var m build.Report
	if json.Unmarshal(b, &m) == nil && m.Project.Adapt != nil {
		return customSeed(dir, m.Project)
	}
	if json.Unmarshal(b, &m) != nil || m.Project.Database != "ry-vue" || len(m.Project.Scripts) != 16 || m.Project.Scripts[0] != "init.sql" {
		return "", errors.New("FIXTURE 仅支持 C2C 基线")
	}
	root, e := os.OpenRoot(filepath.Join(dir, "sql"))
	if e != nil {
		return "", e
	}
	defer root.Close()
	init, e := root.ReadFile("init.sql")
	if e != nil {
		return "", e
	}
	n := 1
	var output strings.Builder
	for _, l := range strings.Split(string(init), "\n") {
		parts := importLine.FindStringSubmatch(strings.TrimSpace(l))
		if parts == nil {
			output.WriteString(l + "\n")
			continue
		}
		name := parts[1]
		if n >= len(m.Project.Scripts) || name != m.Project.Scripts[n] {
			return "", errors.New("SQL_ORDER 引用顺序与清单不符")
		}
		sub, e := root.ReadFile(name)
		if e != nil {
			return "", e
		}
		output.Write(sub)
		output.WriteString("\n")
		n++
	}
	if n != len(m.Project.Scripts) {
		return "", errors.New("SQL_COUNT 导入清单不完整")
	}
	return output.String(), nil
}

// Persistent no-database marker is decoupled from product branding.
const (
	noDB          = "-- no database\n"
	legacyNoDBP2A = "-- project2app no database\n"
	legacyNoDBRC  = "-- runcask no database\n"
)

func customSeed(dir string, p detect.Project) (string, error) {
	a := p.Adapt
	if !detect.ValidRoute(a.Entry) || p.API != "" && !detect.ValidRoute(p.API) {
		return "", errors.New("ROUTE 无效的本地路径")
	}
	if a.Frontend != "" {
		if st, e := os.Stat(filepath.Join(dir, "web", "index.html")); e != nil || !st.Mode().IsRegular() || p.API == "" {
			return "", errors.New("WEB 缺少前端入口或接口前缀")
		}
	}
	if p.Database == "" && len(p.Scripts) == 0 {
		return noDB, nil
	}
	if !detect.ValidDatabase(p.Database) {
		return "", errors.New("DATABASE 无效的数据库名")
	}
	var sql strings.Builder
	if p.UsesManagedSQL() {
		if p.UsesJDBC() {
			if e := jvm.CheckDrivers(filepath.Join(dir, "jdbc"), p.DBKind); e != nil {
				return "", e
			}
		}
		sql.WriteString("p2a-" + p.DBKind + "\n" + p.Database + "\n")
	} else {
		sql.WriteString(schemaStart(p.Database))
	}
	if len(p.Scripts) > 0 {
		r, e := os.OpenRoot(filepath.Join(dir, "sql"))
		if e != nil {
			return "", e
		}
		defer r.Close()
		for j := range p.Scripts {
			b, e := r.ReadFile(fmt.Sprintf("%04d.sql", j+1))
			if e != nil {
				return "", fmt.Errorf("SQL_ORDER 缺少第 %d 段", j+1)
			}
			if p.UsesManagedSQL() {
				fmt.Fprintf(&sql, "%d:", len(b))
			}
			sql.Write(b)
			sql.WriteByte('\n')
		}
	}
	return sql.String(), nil
}
func schemaStart(name string) string {
	return fmt.Sprintf("CREATE DATABASE IF NOT EXISTS `%s` CHARACTER SET utf8mb4;\nUSE `%s`;\n", name, name)
}
func (i *instance) seed(script string) error { return i.runSeed(script, false) }
func (i *instance) permissions() error {
	db := "`" + strings.ReplaceAll(i.project.Database, "_", "\\_") + "`.*"
	grants := "SELECT,INSERT,UPDATE,DELETE"
	if i.project.Adapt.DDL {
		grants += ",CREATE,ALTER,DROP,INDEX,REFERENCES,CREATE VIEW,SHOW VIEW,TRIGGER,CREATE ROUTINE,ALTER ROUTINE,EXECUTE,CREATE TEMPORARY TABLES,LOCK TABLES"
	}
	_, e := i.admin("REVOKE ALL PRIVILEGES ON " + db + " FROM 'p2a'@'127.0.0.1'; GRANT " + grants + " ON " + db + " TO 'p2a'@'127.0.0.1';")
	return e
}
func (i *instance) runSeed(script string, upgrade bool) error {
	db := "`ry-vue`.*"
	if i.project.Adapt != nil {
		db = "`" + strings.ReplaceAll(i.project.Database, "_", "\\_") + "`.*"
	}
	seed := random()
	_, e := i.admin("CREATE USER 'seed'@'127.0.0.1' IDENTIFIED BY '" + seed + "'; GRANT ALL ON " + db + " TO 'seed'@'127.0.0.1';")
	if e != nil {
		return e
	}
	if _, e = i.query(i.ctx, "seed", seed, script); e != nil {
		return fmt.Errorf("SEED %w", e)
	}
	if upgrade {
		_, e = i.admin("DROP USER 'seed'@'127.0.0.1';")
		return e
	}
	_, e = i.admin("DROP USER 'seed'@'127.0.0.1'; CREATE USER 'p2a'@'127.0.0.1' IDENTIFIED BY '" + i.app + "'; GRANT SELECT,INSERT,UPDATE,DELETE ON " + db + " TO 'p2a'@'127.0.0.1';")
	return e
}
func (i *instance) counts() (Counts, error) {
	rows, e := i.query(i.ctx, "p2a", i.app, "USE `ry-vue`; SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE(); SELECT COUNT(*) FROM biz_item; SELECT COUNT(*) FROM trade_order; SELECT COUNT(*) FROM escrow_flow; SELECT COUNT(*) FROM biz_chat_message;")
	if e != nil {
		return Counts{}, e
	}
	var c Counts
	if _, e = fmt.Sscan(rows, &c.Tables, &c.Items, &c.Orders, &c.Escrow, &c.Messages); e != nil {
		return c, errors.New("MYSQL_COUNTS 无法读取基线")
	}
	if c != (Counts{39, 11, 4, 4, 8}) {
		return c, fmt.Errorf("MYSQL_COUNTS 基线不符 %v", c)
	}
	return c, nil
}
