package probe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runcask/internal/build"
	"runtime"
	"strconv"
	"strings"
	"time"
)

var mysqlVersion = regexp.MustCompile("Ver ([0-9]+[.][0-9]+[.][0-9]+)")

func Check(ctx context.Context, c Config, preview time.Duration) (r Result, err error) {
	began := time.Now()
	r = Result{Version: Version, Platform: runtime.GOOS + "/" + runtime.GOARCH, Cache: "Redis"}
	if c.Garnet {
		r.Cache = "Garnet"
	}
	defer func() {
		r.DurationMS = time.Since(began).Milliseconds()
		if err != nil {
			r.Failure = err.Error()
		}
	}()
	if err = c.resolve(); err != nil {
		return
	}
	if build.Verify(c.Bundle) != nil {
		return r, errors.New("BUNDLE 输入目录完整性校验失败")
	}
	sql, err := seedText(c.Bundle)
	if err != nil {
		return
	}
	dir, err := os.MkdirTemp("", "p2a-")
	if err != nil {
		return
	}
	defer func() {
		if e := os.RemoveAll(dir); e != nil {
			err = errors.Join(err, errors.New("CLEANUP 临时目录清理失败"))
		}
	}()
	ps, err := ports()
	if err != nil {
		return
	}
	i := instance{dir: dir, cfg: c, ctx: ctx, report: &r, port: ps[0], web: ps[1], cachePort: ps[2], master: random(), app: random(), secret: random()}
	i.pass("C2C 输入完整性与 16 个 SQL 文件顺序")
	r.Java, err = i.version(binary(c.JavaHome, "java"), "-version")
	if err != nil {
		return
	}
	if !strings.Contains(r.Java, "\"17.") {
		return r, errors.New("JRE_VERSION 需要 Java 17")
	}
	dbv, err := i.version(binary(c.MySQLHome, "mysqld"), "--no-defaults", "--version")
	if err != nil {
		return
	}
	v := mysqlVersion.FindStringSubmatch(dbv)
	if len(v) < 2 || !strings.HasPrefix(v[1], "8.4.") {
		return r, errors.New("DB_VERSION 需要 MySQL 8.4")
	}
	r.MySQL = v[1]
	r.CacheVersion, err = i.version(c.Cache, "--version")
	if err != nil {
		return
	}
	i.pass("Java 17、MySQL 8.4 和 " + r.Cache + " 可执行文件")
	cache, err := i.startCache()
	if err != nil {
		return
	}
	defer cache.stop()
	if err = i.checkCache(); err != nil {
		return
	}
	if err = i.initDB(); err != nil {
		return
	}
	db, err := i.startDB()
	if err != nil {
		return
	}
	defer func() {
		if db != nil && db.alive() {
			err = errors.Join(err, i.shutdownDB(db))
		}
	}()
	if err = i.seed(sql); err != nil {
		return
	}
	r.Before, err = i.counts()
	if err != nil {
		return
	}
	i.pass("全新 MySQL 实例导入，使用限权账户核对 39 张表和交易数据")
	if err = i.shutdownDB(db); err != nil {
		return
	}
	db, err = i.startDB()
	if err != nil {
		return
	}
	r.After, err = i.counts()
	if err != nil {
		return
	}
	i.pass("同一数据目录重启，未重复执行初始化")
	jar, err := i.startJava()
	if err != nil {
		return
	}
	defer jar.stop()
	if err = i.checkAPI(); err != nil {
		return
	}
	if err = i.preview(preview, jar, db, cache); err != nil {
		return
	}
	if !cache.alive() || !db.alive() || !jar.alive() {
		return r, errors.New("EARLY_EXIT 服务提前退出")
	}
	jar.stop()
	if err = i.shutdownDB(db); err != nil {
		return
	}
	cache.stop()
	i.pass("独立进程均已退出")
	return
}
func (i *instance) javaConfig() map[string]any {
	// Actuator shares the loopback-only application listener. Spring rejects a
	// separate management bind address when both ports are identical.
	cfg := map[string]any{"server.address": "127.0.0.1", "server.port": i.web, "management.server.port": i.web}
	if db := i.project.Database; db != "" {
		url, pass := i.connection()
		for _, prefix := range []string{"spring.datasource.", "spring.datasource.druid.master."} {
			cfg[prefix+"url"] = url
			cfg[prefix+"username"] = "p2a"
			cfg[prefix+"password"] = pass
			if i.project.UsesJDBC() {
				cfg[prefix+"driver-class-name"] = map[string]string{"postgresql": "org.postgresql.Driver", "h2": "org.h2.Driver", "sqlite": "org.sqlite.JDBC"}[i.project.DBKind]
			}
		}
		cfg["spring.datasource.druid.slave.enabled"] = false
		cfg["spring.datasource.druid.statViewServlet.enabled"] = false
		if i.project.DBKind == "h2" && i.project.Adapt.H2AutoSchema {
			cfg["spring.jpa.hibernate.ddl-auto"] = "update"
		}
		if !(i.project.MySQL() && i.project.Adapt != nil && i.project.Adapt.DDL && len(i.project.Scripts) == 0) {
			cfg["spring.sql.init.mode"] = "never"
			cfg["spring.datasource.initialization-mode"] = "never"
		}
	}
	if i.project.Redis {
		for _, prefix := range []string{"spring.redis.", "spring.data.redis."} {
			cfg[prefix+"host"] = "127.0.0.1"
			cfg[prefix+"port"] = i.cachePort
			cfg[prefix+"password"] = i.secret
			cfg[prefix+"url"] = "redis://:" + i.secret + "@" + local(i.cachePort) + "/0"
		}
	}
	if i.project.Adapt.C2C {
		cfg["ruoyi.profile"] = filepath.Join(i.dir, "uploads")
		cfg["token.secret"] = random()
	}
	return cfg
}
func (i *instance) httpReady() bool {
	path := "/"
	if i.project.Adapt.Frontend == "" {
		path = i.project.Adapt.Entry
	}
	health := i.health
	if health == "" {
		health = i.project.Adapt.Health
	}
	if health != "" {
		path = health
	}
	client := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(i.ctx, http.MethodGet, "http://"+local(i.web)+path, nil)
	if err != nil {
		return false
	}
	req.Header.Set("X-Runcask-Probe", "ready")
	res, err := client.Do(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	n := res.StatusCode
	if health != "" {
		return n >= 200 && n < 300
	}
	return n >= 200 && n < 400 || n == 401 || n == 403 || n == 404 && path == "/"
}

// Keep credentials out of process arguments and the persisted build report.
func (i *instance) frameworkEnv(spring []byte) []string {
	port := strconv.Itoa(i.web)
	env := []string{"PORT=" + port, "HOST=127.0.0.1", "SERVER_ADDRESS=127.0.0.1", "SERVER_PORT=" + port}
	engine := i.project.Engine()
	if engine == "spring" {
		return append(env, "SPRING_APPLICATION_JSON="+string(spring))
	}
	url, pass := i.connection()
	redis := "redis://:" + i.secret + "@" + local(i.cachePort) + "/0"
	base, rkey := "DB_", "REDIS_URL"
	switch engine {
	case "quarkus":
		env = append(env, "QUARKUS_HTTP_HOST=127.0.0.1", "QUARKUS_HTTP_PORT="+port, "QUARKUS_MANAGEMENT_ENABLED=false", "QUARKUS_MANAGEMENT_HOST=127.0.0.1")
		base = "QUARKUS_DATASOURCE_"
		rkey = "QUARKUS_REDIS_HOSTS"
	case "micronaut":
		env = append(env, "MICRONAUT_SERVER_HOST=127.0.0.1", "MICRONAUT_SERVER_PORT="+port)
		base = "DATASOURCES_DEFAULT_"
		rkey = "REDIS_URI"
	}
	if i.project.Database != "" {
		key := base + "URL"
		if engine == "quarkus" {
			key = base + "JDBC_URL"
		}
		env = append(env, key+"="+url, base+"USERNAME=p2a", base+"PASSWORD="+pass)
	}
	if i.project.Redis {
		env = append(env, rkey+"="+redis)
	}
	return env
}
func (i *instance) startJava() (*child, error) {
	cfg := map[string]any{
		"server.address": "127.0.0.1", "server.port": i.web,
		"spring.datasource.druid.master.url":      fmt.Sprintf("jdbc:mysql://127.0.0.1:%d/ry-vue?useUnicode=true&characterEncoding=utf8&useSSL=false&allowPublicKeyRetrieval=true&serverTimezone=Asia/Shanghai", i.port),
		"spring.datasource.druid.master.username": "p2a", "spring.datasource.druid.master.password": i.app,
		"spring.datasource.druid.slave.enabled": false, "spring.datasource.druid.statViewServlet.enabled": false,
		"spring.data.redis.host": "127.0.0.1", "spring.data.redis.port": i.cachePort, "spring.data.redis.password": i.secret,
		"ruoyi.profile": filepath.Join(i.dir, "uploads"), "token.secret": random(),
	}
	if i.project.Adapt != nil {
		cfg = i.javaConfig()
	}
	b, e := json.Marshal(cfg)
	if e != nil {
		return nil, e
	}
	args, e := i.launchArgs()
	if e != nil {
		return nil, e
	}
	cmd := i.command(context.Background(), binary(i.cfg.JavaHome, "java"), args...)
	cmd.Env = append(cmd.Env, i.frameworkEnv(b)...)
	cmd.Env = append(cmd.Env, i.extraEnv...)
	finish := build.WatchStartupLog(cmd, i.cfg.LogFile)
	p, e := start(cmd)
	if e != nil {
		return nil, e
	}
	e = i.ready(p, "JAVA", 65*time.Second, func() bool {
		if i.project.Adapt != nil {
			return i.httpReady()
		}
		return i.captcha()
	})
	e = finish(e)
	if e != nil {
		p.stop()
		return nil, e
	}
	if i.project.Adapt != nil {
		return p, nil
	}
	i.pass("真实 JAR 已启动，验证码图片有效且对应缓存存在")
	return p, nil
}
