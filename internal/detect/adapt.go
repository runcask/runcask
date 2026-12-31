package detect

import (
	"archive/zip"
	"encoding/json"
	"encoding/xml"
	"fmt"

	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// Choices contains source-side overrides. Only the resolved, portable Plan goes in the bundle.
type Choices struct{ Backend, Module, Frontend, Jar, DB, Database, SQL, Cache, API, Entry, Prefix, JVM, Framework, Heap, Health, Routes, WebDir, DDL, UILabels string }
type Plan struct {
	UILabelHashes                                                     []string            `json:",omitempty"`
	HeapMB                                                            int                 `json:",omitempty"`
	Health                                                            string              `json:",omitempty"`
	Routes                                                            []string            `json:",omitempty"`
	WebManager                                                        string              `json:",omitempty"`
	DDL                                                               bool                `json:",omitempty"`
	H2AutoSchema                                                      bool                `json:",omitempty"`
	Candidates                                                        map[string][]string `json:",omitempty"`
	BootWar                                                           bool                `json:",omitempty"`
	StartFile                                                         string              `json:",omitempty"`
	StartArgs                                                         []string            `json:",omitempty"`
	NodeManager                                                       string              `json:",omitempty"`
	NodeBuild                                                         string              `json:",omitempty"`
	Runtime                                                           int
	Framework                                                         string
	Tool, Backend, Module, Frontend, WebScript, WebOutput, Jar, Entry string
	Strip, Wrapper, C2C                                               bool
}

var dbName = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_-]{0,62}$")
var route = regexp.MustCompile("^/[a-zA-Z0-9_./-]*$")

func (o Choices) ValidateOptions() error {
	if _, e := o.LabelHashes(); e != nil {
		return e
	}
	if o.Heap != "" {
		n, e := strconv.Atoi(o.Heap)
		if e != nil || n < 128 || n > 16384 {
			return fmt.Errorf("Java 堆上限应在 128 到 16384 MB 之间")
		}
	}
	if o.Health != "" && !ValidRoute(o.Health) {
		return fmt.Errorf("健康检查必须是本地路径")
	}
	if o.Routes != "" {
		for _, v := range strings.Split(o.Routes, ",") {
			s := strings.TrimSpace(v)
			if !ValidRoute(s) || strings.HasSuffix(s, "/") {
				return fmt.Errorf("附加代理请用逗号分隔，如 /files,/ws")
			}
		}
	}
	if o.WebDir != "" && (!local(o.WebDir) || o.WebDir == "." || strings.Contains("/"+o.WebDir+"/", "/node_modules/") || strings.Contains("/"+o.WebDir, "/.")) {
		return fmt.Errorf("前端产物需指定前端目录内的子目录")
	}
	if o.DDL != "" && o.DDL != "on" {
		return fmt.Errorf("无效的 DDL 设置")
	}
	return nil
}
func (a *Plan) Manager() string {
	if a != nil && (a.WebManager == "pnpm" || a.WebManager == "yarn") {
		return a.WebManager
	}
	return "npm"
}
func ValidDatabase(name string) bool {
	return dbName.MatchString(name) && !slices.Contains([]string{"mysql", "sys", "information_schema", "performance_schema"}, strings.ToLower(name))
}
func ValidRoute(s string) bool {
	return route.MatchString(s) && !strings.Contains(s, "..") && !strings.Contains(s, "//")
}
func local(s string) bool {
	return fs.ValidPath(s) && !strings.ContainsAny(s, "\\:\x00") && filepath.IsLocal(s)
}
func isArchiveName(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".jar" || ext == ".war"
}
func has(r *os.Root, n string) bool { f, e := r.Stat(n); return e == nil && f.Mode().IsRegular() }
func readSmall(r *os.Root, n string) string {
	if f, e := r.Stat(n); e == nil && f.Mode().IsRegular() && f.Size() < 2<<20 {
		b, _ := r.ReadFile(n)
		return string(b)
	}
	return ""
}
func entries(r *os.Root, dir string) []string {
	ds, _ := fs.ReadDir(r.FS(), dir)
	var out []string
	for _, d := range ds {
		if d.IsDir() && !strings.HasPrefix(d.Name(), ".") && !slices.Contains([]string{"node_modules", "target", "dist", "build", "vendor", "logs", "local"}, d.Name()) {
			out = append(out, path.Join(dir, d.Name()))
		}
	}
	return out
}
func javaTool(r *os.Root, dir string) string {
	if has(r, path.Join(dir, "pom.xml")) {
		return "maven"
	}
	if has(r, path.Join(dir, "build.gradle")) || has(r, path.Join(dir, "build.gradle.kts")) {
		return "gradle"
	}
	return ""
}
func tool(r *os.Root, dir string) string {
	if t := javaTool(r, dir); t != "" {
		return t
	}
	if isNodeBackend(r, dir) {
		return "node"
	}
	if isPythonBackend(r, dir) {
		return "python"
	}
	return ""
}
func Scan(root string) Project { return Inspect(root, Choices{}) }
func inspectSingle(root string, o Choices) Project {
	p := Project{Version: Version, Evidence: map[string]string{}}
	r, e := os.OpenRoot(root)
	if e != nil {
		p.fail("ROOT", ".", "无法打开项目目录")
		return p
	}
	defer r.Close()
	c2c := has(r, "backend/sql/c2c_trade.sql") && has(r, "backend/ruoyi-trade/pom.xml") && has(r, "frontend/package.json")
	defaults := o
	if defaults.JVM == "17" {
		defaults.JVM = ""
	}
	if defaults.Framework == "spring" {
		defaults.Framework = ""
	}
	if c2c && defaults == (Choices{}) {
		return scanC2C(root)
	}
	a := &Plan{Entry: o.Entry, Candidates: map[string][]string{}}
	p.Adapt = a
	if e := o.ValidateOptions(); e != nil {
		p.fail("OPTIONS", ".", e.Error())
		return p
	}
	a.HeapMB, _ = strconv.Atoi(o.Heap)
	a.Health = o.Health
	a.DDL = o.DDL == "on"
	a.UILabelHashes, _ = o.LabelHashes()
	if o.Routes != "" {
		for _, s := range strings.Split(o.Routes, ",") {
			a.Routes = append(a.Routes, strings.TrimSpace(s))
		}
	}
	var drivers driverHints
	for _, s := range []string{o.Backend, o.Module, o.Frontend, o.Jar} {
		if s != "" && !local(s) {
			p.fail("PATH", s, "请填项目内的相对路径，不允许越界")
			return p
		}
	}
	if !slices.Contains([]string{"", "mysql", "h2", "sqlite", "postgresql", "none"}, o.DB) || !slices.Contains([]string{"", "on", "off"}, o.Cache) || !slices.Contains([]string{"", "strip", "keep"}, o.Prefix) {
		p.fail("OPTION", ".", "不支持的运行选项")
		return p
	}
	if o.Jar != "" {
		if o.Backend != "" || o.Module != "" {
			p.fail("JAR", o.Jar, "使用已有 JAR 时请清空后端目录和启动模块")
			return p
		}
		a.Jar = o.Jar
	} else if o.Backend != "" {
		a.Backend = o.Backend
	} else if javaTool(r, ".") != "" || moduleTool(r, ".", o.Module) != "" {
		a.Backend = "."
	} else {
		var javaDirs, polyDirs []string
		for _, d := range entries(r, ".") {
			if javaTool(r, d) != "" {
				javaDirs = append(javaDirs, d)
			} else if !slices.Contains([]string{"tools", "scripts", "docs", "test", "tests", "examples"}, d) && tool(r, d) != "" {
				polyDirs = append(polyDirs, d)
			}
		}
		if len(javaDirs) > 1 {
			a.Candidates["Backend"] = javaDirs
			p.fail("MULTI_ROOT", ".", "发现多个后端，请选择目录："+strings.Join(javaDirs, "、"))
			return p
		}
		if len(javaDirs) == 1 {
			a.Backend = javaDirs[0]
		} else if tool(r, ".") != "" {
			a.Backend = "."
		} else if len(polyDirs) > 1 {
			a.Candidates["Backend"] = polyDirs
			p.fail("MULTI_ROOT", ".", "发现多个后端，请选择目录："+strings.Join(polyDirs, "、"))
			return p
		} else if len(polyDirs) == 1 {
			a.Backend = polyDirs[0]
		} else {
			var jars []string
			if ds, err := fs.ReadDir(r.FS(), "."); err == nil {
				for _, d := range ds {
					if !d.IsDir() && isArchiveName(d.Name()) && has(r, d.Name()) {
						jars = append(jars, d.Name())
					}
				}
			}
			if len(jars) != 1 {
				if len(jars) > 1 {
					a.Candidates["Jar"] = jars
					p.fail("JAR_MULTI", ".", "找到多个 JAR，请选择要启动的文件")
					return p
				}
				p.fail("JAVA_ROOT", ".", "请指定 Maven / Gradle / Python / Node.js 后端目录或可执行 JAR 相对路径")
				return p
			}
			a.Jar = jars[0]
		}
	}
	var hints, pomHints string
	if a.Jar != "" {
		a.Tool = "jar"
		if strings.EqualFold(path.Base(a.Jar), "quarkus-run.jar") {
			p.fail("QUARKUS", a.Jar, "请使用独立 uber-jar，或选择源码让工作台重新打包")
			return p
		}
		p.Name = path.Base(a.Jar)
		p.Module = a.Jar
		if !has(r, a.Jar) || !isArchiveName(a.Jar) {
			p.fail("JAR", a.Jar, "缺少可执行 JAR")
			return p
		}
		f, err := r.Open(a.Jar)
		if err != nil {
			p.fail("JAR", a.Jar, "无法打开 JAR")
			return p
		}
		defer f.Close()
		st, _ := f.Stat()
		j, err := zip.NewReader(f, st.Size())
		if err != nil {
			p.fail("JAR", a.Jar, "JAR 格式无效")
			return p
		}
		_, required, err := JarEntry(j)
		if err != nil {
			if strings.EqualFold(path.Ext(a.Jar), ".war") {
				p.fail("JAR_ENTRY", a.Jar, "需要能用 java -jar 直接启动的 WAR。请构建 bootWar，外置容器部署包无法独立启动。")
			} else {
				p.fail("JAR_ENTRY", a.Jar, err.Error())
			}
			return p
		}
		p.Java = strconv.Itoa(required)
		var q, m, spring bool
		for _, v := range j.File {
			drivers.library(v.Name)
			q = q || strings.HasPrefix(v.Name, "io/quarkus/")
			m = m || strings.HasPrefix(v.Name, "io/micronaut/")
			spring = spring || strings.HasPrefix(v.Name, "org/springframework/boot/")

			if v.Name == "application.properties" || v.Name == "application.yml" || v.Name == "application.yaml" || v.Name == "META-INF/MANIFEST.MF" || strings.HasPrefix(v.Name, "BOOT-INF/classes/application") || strings.HasPrefix(v.Name, "WEB-INF/classes/application") {
				if v.UncompressedSize64 > 2<<20 {
					continue
				}
				rc, e := v.Open()
				if e == nil {
					b, _ := io.ReadAll(io.LimitReader(rc, 2<<20))
					rc.Close()
					hints += "\n" + string(b)
				}
			}
			if strings.Contains(v.Name, "BOOT-INF/lib/mysql-connector") || strings.HasPrefix(v.Name, "WEB-INF/lib/mysql-connector") {
				hints += " mysql-connector"
			}
			if strings.Contains(v.Name, "BOOT-INF/lib/spring-data-redis") || strings.HasPrefix(v.Name, "WEB-INF/lib/spring-data-redis") {
				hints += " data-redis"
			}
		}
		if q {
			hints += " io.quarkus"
		}
		if m {
			hints += " io.micronaut"
		}
		if spring {
			hints += " spring-boot"
		}
		if !strings.Contains(hints, "Main-Class:") {
			p.fail("JAR_ENTRY", a.Jar, "未发现 Main-Class")
		}
		if m := regexp.MustCompile("Spring-Boot-Version: ([^\\s]+)").FindStringSubmatch(hints); m != nil {
			p.SpringBoot = m[1]
		}
		p.warn("TRUST_JAR", a.Jar, "仅运行可信的自包含 HTTP JAR 或可执行 WAR，需支持指定本机端口。")
	} else {
		a.Tool = tool(r, a.Backend)
		if javaTool(r, a.Backend) == "" {
			if explicit := moduleTool(r, a.Backend, o.Module); explicit != "" {
				a.Tool = explicit
			}
		}
		if a.Tool == "" {
			if isPythonFramework(o.Framework) {
				a.Tool = "python"
			} else if isNodeFramework(o.Framework) {
				a.Tool = "node"
			} else {
				p.fail("BUILD", a.Backend, "未找到 pom.xml、Gradle、Python 或 Node.js 后端项目文件")
				return p
			}
		}
		if a.Tool == "python" {
			hints = detectPython(root, r, &p, o, &drivers)
			if !p.Ready() {
				return p
			}
		} else if a.Tool == "node" {
			hints = detectNode(root, r, &p, o, &drivers)
			if !p.Ready() {
				return p
			}
		} else {
			a.Module = o.Module
			p.Name = filepath.Base(root)
			if a.Tool == "maven" {
				var pom struct {
					ID      string   `xml:"artifactId"`
					Java    string   `xml:"properties>java.version"`
					Target  string   `xml:"properties>maven.compiler.release"`
					Source  string   `xml:"properties>maven.compiler.source"`
					Spring  string   `xml:"properties>spring-boot.version"`
					Parent  string   `xml:"parent>artifactId"`
					ParentV string   `xml:"parent>version"`
					Modules []string `xml:"modules>module"`
				}
				hints = readSmall(r, path.Join(a.Backend, "pom.xml"))
				pomHints = hints
				if xml.Unmarshal([]byte(hints), &pom) != nil {
					p.fail("POM", a.Backend, "无法读取 Maven 项目")
					return p
				}
				p.Name = pom.ID
				p.Java = pom.Java
				if p.Java == "" {
					p.Java = pom.Target
				}
				if p.Java == "" {
					p.Java = pom.Source
				}
				p.SpringBoot = pom.Spring
				if p.SpringBoot == "" && strings.HasPrefix(pom.Parent, "spring-boot") {
					p.SpringBoot = pom.ParentV
				}
				p.Modules = pom.Modules
				if a.Module == "" && len(p.Modules) > 0 {
					var runnable []string
					for _, m := range p.Modules {
						if !local(m) {
							p.fail("MODULE_PATH", m, "模块必须位于工程内")
							continue
						}
						sub := readSmall(r, path.Join(a.Backend, m, "pom.xml"))
						if strings.Contains(sub, "spring-boot-maven-plugin") || strings.Contains(sub, "<mainClass>") || strings.Contains(sub, "quarkus-maven-plugin") || strings.Contains(sub, "micronaut-maven-plugin") {
							runnable = append(runnable, m)
						}
					}
					if len(runnable) == 1 {
						a.Module = runnable[0]
					} else if len(p.Modules) == 1 {
						a.Module = p.Modules[0]
					} else {
						a.Candidates["Module"] = p.Modules
						p.fail("MULTI_MODULE", a.Backend, "请从模块中指定启动入口："+strings.Join(p.Modules, "、"))
					}
				}
				if a.Module != "" {
					sub := readSmall(r, path.Join(a.Backend, a.Module, "pom.xml"))
					hints += "\n" + sub
					pomHints += "\n" + sub
				}
			} else {
				hints = gradleText(r, a.Backend)
				a.Wrapper = hasGradleWrapper(r, a.Backend, runtime.GOOS)
				if a.Module == "" {
					var apps []string
					for _, sub := range entries(r, a.Backend) {
						if javaTool(r, sub) == "gradle" && regexp.MustCompile(`org\.springframework\.boot|io\.quarkus|io\.micronaut\.application|\bapplication\b`).MatchString(gradleText(r, sub)) {
							apps = append(apps, path.Base(sub))
						}
					}
					if len(apps) == 1 {
						a.Module = apps[0]
					} else if len(apps) > 1 {
						a.Candidates["Module"] = apps
						p.fail("MULTI_MODULE", a.Backend, "请指定 Gradle 启动模块："+strings.Join(apps, "、"))
					}
				}
				if a.Module != "" {
					hints += "\n" + gradleText(r, path.Join(a.Backend, a.Module))
				}
				if m := regexp.MustCompile(`(?:JavaLanguageVersion\.of\(\s*|options\.release\.set\(\s*|VERSION_(?:1_)?|(?:sourceCompatibility|targetCompatibility)\s*=\s*['"]?)(?:1\.)?([0-9]+)`).FindStringSubmatch(hints); m != nil {
					p.Java = m[1]
				}
			}
			if a.Module != "" && (!regexp.MustCompile("^[A-Za-z0-9_][a-zA-Z0-9_./-]*$").MatchString(a.Module) || javaTool(r, path.Join(a.Backend, a.Module)) != a.Tool) {
				p.fail("MODULE", a.Module, "找不到指定模块的构建文件")
			}
			p.Module = a.Module
			if p.Module == "" {
				p.Module = "."
			}

			res := path.Join(a.Backend, a.Module, "src/main/resources")
			for _, pat := range []string{"application*.yml", "application*.yaml", "application*.properties"} {
				names, _ := fs.Glob(r.FS(), path.Join(res, pat))
				for _, n := range names {
					hints += "\n" + readSmall(r, n)
				}
			}
			a.C2C = c2c && a.Backend == "backend" && a.Module == "ruoyi-admin"
		}
	}
	if p.IsJava() {
		if p.SpringBoot == "" && (strings.Contains(hints, "spring-boot") || strings.Contains(hints, "org.springframework.boot")) {
			p.SpringBoot = "自动识别"
		}
		p.selectJava(o, hints, pomHints)
		if a.Tool == "gradle" && p.Engine() == "spring" {
			script := gradleText(r, path.Join(a.Backend, a.Module))
			a.BootWar = regexp.MustCompile(`(?m)(?:^|[;{\s])(?:id\s*\(?\s*["']war["']|apply\s+plugin\s*:\s*["']war["']|war\s*(?:[;}\n]|$))`).MatchString(regexp.MustCompile(`(?s)/\*.*?\*/|//[^\n]*`).ReplaceAllString(script, ""))
		}
		p.Redis = strings.Contains(hints, "redis-client") || strings.Contains(hints, "redis-lettuce") || strings.Contains(hints, "redis.uri") || strings.Contains(hints, "redis.hosts") || strings.Contains(hints, "data-redis") || strings.Contains(hints, "redis:") || strings.Contains(hints, "redis.host")
	}
	if o.Cache != "" {
		p.Redis = o.Cache == "on"
	}
	if p.IsJava() && o.Cache == "off" && (strings.Contains(hints, "redis.host") || strings.Contains(hints, "redis:") || strings.Contains(hints, "redis.url") || strings.Contains(hints, "redis.uri")) {
		p.fail("CACHE", ".", "发现 Redis 连接配置，请启用独立缓存或移除外部连接配置")
	}
	if p.IsJava() && regexp.MustCompile(`(?i)jdbc:(?:mariadb|oracle|sqlserver):`).MatchString(hints) {
		p.fail("DATABASE", ".", "检测到暂不支持的外部 JDBC 连接，请提供使用独立 MySQL、PostgreSQL、H2 或 SQLite 的演示配置")
	}
	if a.C2C && o.Frontend == "" {
		o.Frontend = "frontend"
	}
	p.findWeb(r, o)
	if a.Entry == "" && a.Frontend == "" && a.Tool != "jar" && p.Engine() == "quarkus" {
		if entries := quarkusEntries(r, a); len(entries) > 0 {
			a.Candidates["Entry"] = entries
			p.warn("API_ENTRY", ".", "检测到可选 GET 入口，请核对默认打开页面或从候选路径中选择")
		}
	}
	if a.Entry == "" && a.Frontend == "" && a.Tool != "jar" && !a.C2C && p.Engine() == "spring" {
		if route := springLanding(r, a); route != "" {
			a.Entry = route
			p.Evidence["entry"] = route
			p.warn("API_ENTRY", route, "未发现静态首页，使用检测到的 GET 接口作为打开页面。可在项目设置中修改")
		}
	}
	if a.Entry == "" {
		a.Entry = "/"
		if a.C2C {
			a.Entry = "/login"
		}
	}
	if !ValidRoute(a.Entry) || p.API != "" && !ValidRoute(p.API) {
		p.fail("ROUTE", a.Entry, "入口和 API 前缀必须是 / 开头的本地路径")
	}
	if p.IsJava() {
		if o.DB == "" && (strings.Contains(hints, "quarkus-jdbc-mysql") || strings.Contains(hints, "datasources.default.url=jdbc:mysql") || strings.Contains(hints, "quarkus.datasource.db-kind=mysql")) {
			o.DB = "mysql"
		}
		drivers.source(r, a)
	}
	drivers.resolve(&p, &o, hints)
	p.findSQL(root, r, o, hints)
	if p.IsJava() && p.DBKind == "h2" && p.Engine() == "spring" && drivers.jpa && !drivers.migration && len(p.Scripts) == 0 && !regexp.MustCompile(`(?i)ddl[-_.]?auto|hbm2ddl|schema-generation`).MatchString(hints) {
		a.H2AutoSchema = true
		p.warn("H2_JPA", ".", "已选择独立 H2 文件库，未检测到迁移或建表配置，演示库使用 Hibernate update 保留重启前的数据")
	}

	return p
}
func gradleText(r *os.Root, d string) string {
	return readSmall(r, path.Join(d, "build.gradle")) + readSmall(r, path.Join(d, "build.gradle.kts"))
}
func (p *Project) findWeb(r *os.Root, o Choices) {
	a := p.Adapt
	d := o.Frontend
	if d == "none" {
		d = ""
	} else if d == "" {
		var matches []string
		for _, v := range append(entries(r, "."), ".") {
			if a.Tool == "node" && v == a.Backend {
				continue
			}
			var pkg struct{ Scripts map[string]string }
			if json.Unmarshal([]byte(readSmall(r, path.Join(v, "package.json"))), &pkg) == nil && (pkg.Scripts["build"] != "" || pkg.Scripts["build:prod"] != "") {
				matches = append(matches, v)
			}
		}
		if len(matches) == 0 {
			for _, candidate := range []string{"dist", "web", "frontend/dist", "ui/dist", "frontend/build"} {
				if has(r, path.Join(candidate, "index.html")) {
					matches = append(matches, candidate)
				}
			}
		}
		if len(matches) == 1 {
			d = matches[0]
		} else if len(matches) > 1 {
			a.Candidates["Frontend"] = matches
			p.fail("WEB_MULTI", ".", "请选择前端目录："+strings.Join(matches, "、"))
		}
	}
	a.Frontend = d
	if d != "" {
		var pkg struct{ Scripts, Dependencies, DevDependencies map[string]string }
		if json.Unmarshal([]byte(readSmall(r, path.Join(d, "package.json"))), &pkg) != nil {
			if d == "." || tool(r, d) != "" {
				p.fail("WEB_PRIVATE", d, "请选择独立的静态目录，避免把后端文件一起发布")
			} else if !has(r, path.Join(d, "index.html")) {
				p.fail("WEB", d, "需要 package.json 或已编译的 index.html")
			} else {
				a.WebOutput = "."
				a.WebScript = "static"
			}
		} else {
			if pkg.Scripts["build:prod"] != "" {
				a.WebScript = "build:prod"
			} else if pkg.Scripts["build"] != "" {
				a.WebScript = "build"
			} else {
				p.fail("NPM", d, "缺少 build 或 build:prod 脚本")
			}
			var managers []string
			for _, entry := range [][2]string{{"package-lock.json", "npm"}, {"pnpm-lock.yaml", "pnpm"}, {"yarn.lock", "yarn"}} {
				if has(r, path.Join(d, entry[0])) {
					managers = append(managers, entry[1])
				}
			}
			if len(managers) != 1 {
				p.fail("LOCK", d, "请保留一个 npm、pnpm 或 Yarn 锁文件，也可指定已构建的静态目录")
			} else if managers[0] != "npm" {
				a.WebManager = managers[0]
			}
			p.Vue = pkg.Dependencies["vue"]
			p.Vite = pkg.DevDependencies["vite"]
			a.WebOutput = "dist"
			if strings.Contains(pkg.Scripts[a.WebScript], "react-scripts") {
				a.WebOutput = "build"
			}
			for _, file := range []string{"vite.config.ts", "vite.config.js", "vite.config.mjs", "vite.config.mts"} {
				txt := readSmall(r, path.Join(d, file))
				if m := regexp.MustCompile(`\boutDir\s*:\s*['"](?:\./)?([^'"]+)['"]`).FindStringSubmatch(txt); m != nil && (Choices{WebDir: m[1]}).ValidateOptions() == nil {
					a.WebOutput = m[1]
					break
				}
			}
			if o.WebDir != "" {
				a.WebOutput = o.WebDir
			}
		}
		p.API = "/api"
		env := readSmall(r, path.Join(d, ".env.production"))
		if m := regexp.MustCompile(`(?m)^\s*(?:VITE_APP_BASE_API|VUE_APP_BASE_API|VITE_API_BASE_URL)\s*=\s*["']?(/[\w./-]*)`).FindStringSubmatch(env); m != nil {
			p.API = m[1]
		}
	}
	if o.API != "" {
		p.API = o.API
	}
	p.API = strings.TrimSuffix(p.API, "/")
	if d != "" && p.API == "" {
		p.fail("PREFIX", d, "独立前端需要非根路径的 API 前缀")
	}
	a.Strip = o.Prefix == "strip" || o.Prefix == "" && p.API == "/prod-api"
}

// GradleWrapperFile returns the platform-specific Gradle Wrapper script name.
func GradleWrapperFile(goos string) string {
	if goos == "windows" {
		return "gradlew.bat"
	}
	return "gradlew"
}

func hasGradleWrapper(r *os.Root, dir, goos string) bool {
	return has(r, path.Join(dir, GradleWrapperFile(goos)))
}
