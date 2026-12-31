package build

import (
	"archive/zip"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runcask/internal/detect"
	"runcask/internal/jvm"
	"runtime"
	"strings"
	"time"
)

//go:embed gradle.init.gradle
var gradleInit []byte

func copyLibraries(ctx context.Context, from, to string) error {
	files, e := os.ReadDir(from)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	for _, f := range files {
		if !f.Type().IsRegular() || !strings.EqualFold(filepath.Ext(f.Name()), ".jar") {
			return errors.New("GRADLE 运行依赖目录含非 JAR 文件")
		}
		if e = copyOne(ctx, filepath.Join(from, f.Name()), filepath.Join(to, f.Name())); e != nil {
			return e
		}
	}
	return nil
}

func ProjectAt(dir string) (detect.Project, error) {
	var m Report
	b, e := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if e != nil {
		return m.Project, e
	}
	if json.Unmarshal(b, &m) != nil || m.Project.Version != detect.Version {
		return m.Project, errors.New("MANIFEST 不支持的清单")
	}
	return m.Project, nil
}
func adaptBuild(ctx context.Context, root, tmp string, p detect.Project, o Options) (Report, error) {
	rep := Report{Project: p, Node: "—", NPM: "—", Maven: "—"}
	a := p.Adapt
	if !p.Ready() {
		return rep, errors.New("SCAN 请先处理项目识别问题")
	}
	home := ""
	if p.IsJava() {
		home = jvm.Home(p.JVM(), "")
		if a.Tool != "jar" && !jvm.Matches(home, p.JVM()) {
			return rep, fmt.Errorf("JDK 缺少 Java %d，请检查项目运行库与 JDK 路径", p.JVM())
		}
	}
	src := filepath.Join(tmp, "source")
	back := filepath.Join(src, "server")
	front := filepath.Join(src, "ui")
	dest := filepath.Join(tmp, "bundle")
	if e := os.MkdirAll(dest, 0700); e != nil {
		return rep, e
	}
	r, e := os.OpenRoot(root)
	if e != nil {
		return rep, e
	}
	defer r.Close()
	if p.UsesJDBC() {
		if e = jvm.CheckDrivers(jvm.Portable(), p.DBKind); e != nil {
			return rep, e
		}
		for _, d := range jvm.Drivers(p.DBKind) {
			if e = copyOne(ctx, filepath.Join(jvm.Portable(), d.Name), filepath.Join(dest, "jdbc", d.Name)); e != nil {
				return rep, e
			}
		}
	}
	if p.Database != "" {
		scripts, e := detect.ReadSQLKind(root, p.DBKind, detect.SQLInputs(r, *a, o.Choices))
		if e != nil {
			return rep, e
		}
		if len(scripts) != len(p.Scripts) {
			return rep, errors.New("SQL 清单已变化，请重新扫描")
		}
		if e = os.MkdirAll(filepath.Join(dest, "sql"), 0700); e != nil {
			return rep, e
		}
		for i, f := range scripts {
			if e := ctx.Err(); e != nil {
				return rep, e
			}
			if f.Name != p.Scripts[i] {
				return rep, errors.New("SQL 顺序变化")
			}
			if e = os.WriteFile(filepath.Join(dest, "sql", fmt.Sprintf("%04d.sql", i+1)), []byte(f.Text), 0600); e != nil {
				return rep, e
			}
		}
	}
	if a.Tool == "jar" {
		if e = copyOne(ctx, filepath.Join(root, a.Jar), filepath.Join(src, "app.jar")); e != nil {
			return rep, e
		}
	} else {
		entry := ""
		if p.IsNode() && a.NodeBuild == "" || p.IsPython() {
			entry = a.StartFile
		}
		if e = copyTreeForEntry(ctx, filepath.Join(root, a.Backend), back, true, entry, p.IsNode()); e != nil {
			return rep, e
		}
		if a.C2C {
			if e = cleanResources(filepath.Join(back, a.Module, "src/main/resources")); e != nil {
				return rep, e
			}
		}
	}
	if a.Frontend != "" {
		if e = copyTree(ctx, filepath.Join(root, a.Frontend), front, a.WebScript != "static"); e != nil {
			return rep, e
		}
	}
	if a.C2C && a.Frontend != "" && a.WebScript != "static" {
		if e = cleanLogin(front); e != nil {
			return rep, e
		}
	}
	rep.Revision, rep.Worktree = revision(ctx, root)
	rep.Inputs, e = inventoryContext(ctx, src)
	if e != nil {
		return rep, e
	}
	hit := o.plan(ctx, &rep)
	run := func(dir string, args []string, code string) error {
		started := time.Now()
		tool := args[0]
		if tool == "gradle" {
			tool = jvm.Gradle(p.JVM())
		}
		cmd := exec.CommandContext(ctx, jvm.ResolveTool(tool), args[1:]...)
		cmd.Dir = dir
		if err := o.repository(cmd, tmp); err != nil {
			return err
		}
		cmd.Env = append(os.Environ(), "npm_config_logs_dir="+filepath.Join(tmp, "npm-logs"), "npm_config_update_notifier=false")
		o.configureNode(cmd, tool)
		if dir == back && p.IsNode() && tool == "yarn" {
			// Standalone Node runs directly, without a Yarn PnP loader.
			cmd.Env = append(cmd.Env, "YARN_NODE_LINKER=node-modules")
		}
		if dir == back && p.IsJava() && home != "" {
			cmd.Env = append(cmd.Env, "JAVA_HOME="+home, "PATH="+filepath.Join(home, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
		}
		if err := runCommandLog(ctx, cmd, code, o.LogFile); err != nil {
			return err
		}
		display := strings.Join(args, " ")
		if code == "PYTHON" {
			// pip receives absolute paths to the private workspace, which are not
			// useful to the recipient of a portable manifest.
			display = "python -m pip install --no-compile --target python-deps -r requirements.txt"
			if o.Offline {
				display += " --no-index"
			}
		}
		rep.Steps = append(rep.Steps, Step{display, time.Since(started).Milliseconds()})
		return nil
	}
	if hit.Web {
		if e = o.reuse(ctx, &rep, true, filepath.Join(dest, "web")); e != nil {
			return rep, e
		}
		if _, e = os.Stat(filepath.Join(dest, "web/index.html")); e != nil {
			return rep, e
		}
	} else if a.Frontend != "" {
		if a.WebScript != "static" {
			o.mark(2, "安装前端依赖")
			rep.Node = o.version(ctx, "node", tmp)
			manager := a.Manager()
			rep.NPM = o.version(ctx, manager, front)
			install := o.commands("")[0]
			if manager != "npm" {
				install = []string{manager, "install", "--frozen-lockfile"}
				if o.Offline {
					install = append(install, "--offline")
				}
				if manager == "yarn" && modernYarn(front, rep.NPM) {
					install = []string{manager, "install", "--immutable"}
				}
			}
			if e = run(front, install, "NPM_CI"); e != nil {
				return rep, e
			}
			o.mark(3, "编译前端")
			if e = run(front, []string{manager, "run", a.WebScript}, "VITE"); e != nil {
				return rep, e
			}
		}
		web := filepath.Join(front, a.WebOutput)
		if a.WebOutput == "dist" && o.Choices.WebDir == "" {
			if _, err := os.Stat(filepath.Join(web, "index.html")); os.IsNotExist(err) {
				var candidates []string
				entries, _ := os.ReadDir(web)
				for _, v := range entries {
					if v.IsDir() {
						d := filepath.Join(web, v.Name(), "browser")
						if st, e := os.Stat(filepath.Join(d, "index.html")); e == nil && st.Mode().IsRegular() {
							candidates = append(candidates, d)
						}
					}
				}
				if len(candidates) == 1 {
					web = candidates[0]
				} else if len(candidates) > 1 {
					return rep, errors.New("WEB_ENTRY 检测到多个前端入口，请指定产物目录")
				}
			}
		}
		real, err := filepath.EvalSymlinks(web)
		rootReal, rootErr := filepath.EvalSymlinks(front)
		rel, relErr := filepath.Rel(front, web)
		if err != nil || rootErr != nil || relErr != nil || real != filepath.Join(rootReal, rel) {
			return rep, errors.New("WEB_ENTRY 前端产物目录不存在或包含链接，请核对路径")
		}
		if _, e = os.Stat(filepath.Join(web, "index.html")); e != nil {
			return rep, errors.New("WEB_ENTRY 找不到前端入口，请指定编译好的静态目录")
		}
		if e = copyTree(ctx, web, filepath.Join(dest, "web"), false); e != nil {
			return rep, e
		}
	}
	if p.IsPython() {
		if e = buildPythonBundle(ctx, back, dest, &rep, p, o, run); e != nil {
			return rep, e
		}
		return rep, nil
	}
	if p.IsNode() {
		if e = buildNodeBundle(ctx, back, dest, &rep, p, o, run); e != nil {
			return rep, e
		}
		return rep, nil
	}
	o.mark(4, "准备 Java 可执行文件")
	jar := filepath.Join(src, "app.jar")
	if hit.Java {
		jar = filepath.Join(dest, "app.jar")
		if e = copyLibraries(ctx, filepath.Join(o.Previous, "lib"), filepath.Join(dest, "lib")); e != nil {
			return rep, e
		}
		if e = o.reuse(ctx, &rep, false, jar); e != nil {
			return rep, e
		}
	} else if a.Tool != "jar" {
		var args []string
		output := "target"
		if a.Tool == "maven" {
			rep.Maven = o.version(ctx, "mvn", back)
			args = []string{"mvn", "-B", "-ntp", "-DskipTests"}
			if p.Engine() == "quarkus" {
				args = append(args, "-Dquarkus.package.jar.type=uber-jar")
			}
			if a.Module != "" {
				args = append(args, "-pl", a.Module, "-am")
			}
			if o.Offline {
				args = append(args, "-o")
			}
			args = append(args, "package")
		} else {
			output = "build/libs"
			args = []string{"gradle"}
			if a.Wrapper {
				wrapperFile := detect.GradleWrapperFile(runtime.GOOS)
				if runtime.GOOS == "windows" {
					args = []string{"cmd.exe", "/c", wrapperFile}
				} else {
					args = []string{"/bin/sh", wrapperFile}
				}
				if o.Offline { // Gradle wrappers may download distributions before --offline is parsed.
					if _, err := exec.LookPath(jvm.Gradle(p.JVM())); err != nil {
						return rep, errors.New("GRADLE 离线构建需要已安装 Gradle，或勾选允许下载依赖")
					}
					args = []string{"gradle"}
				}
			}
			if p.Engine() == "http" {
				if e = os.WriteFile(filepath.Join(back, ".runcask.init.gradle"), gradleInit, 0600); e != nil {
					return rep, e
				}
				args = append(args, "--init-script", ".runcask.init.gradle")
			}
			task := "build"
			switch p.Engine() {
			case "spring":
				task = "bootJar"
				if a.BootWar {
					task = "bootWar"
				}
			case "quarkus":
				task = "quarkusBuild"
				args = append(args, "-Dquarkus.package.jar.type=uber-jar")
				output = "build"
			case "micronaut":
				task = "shadowJar"
			}
			if a.Module != "" {
				task = ":" + strings.ReplaceAll(a.Module, "/", ":") + ":" + task
			}
			args = append(args, task, "--no-daemon", "-x", "test")
			if o.Offline {
				args = append(args, "--offline")
			}
		}
		if e = run(back, args, strings.ToUpper(a.Tool)); e != nil {
			return rep, e
		}
		if a.Tool == "gradle" && p.Engine() == "http" {
			if e = copyLibraries(ctx, filepath.Join(back, a.Module, "build", "p2a-runtime"), filepath.Join(dest, "lib")); e != nil {
				return rep, e
			}
		}
		out := filepath.Join(back, a.Module, output)
		items, err := os.ReadDir(out)
		if err != nil {
			return rep, errors.New("JAR 未生成后端输出目录")
		}
		jar = ""
		preferred := ""
		for _, item := range items {
			if p.Engine() == "quarkus" && strings.HasSuffix(item.Name(), "-runner.jar") {
				preferred = "-runner.jar"
			}
			if p.Engine() == "micronaut" && strings.HasSuffix(item.Name(), "-all.jar") {
				preferred = "-all.jar"
			}
		}
		for _, item := range items {
			if !strings.HasSuffix(strings.ToLower(item.Name()), preferred) || strings.HasPrefix(strings.ToLower(item.Name()), "original-") {
				continue
			}
			ext := strings.ToLower(filepath.Ext(item.Name()))
			if !item.Type().IsRegular() || (ext != ".jar" && ext != ".war") {
				continue
			}
			candidate := filepath.Join(out, item.Name())
			if _, err = entryClass(candidate, 25); err != nil {
				continue
			}
			if jar != "" {
				return rep, errors.New("JAR_MULTI 发现多个可执行文件，请改用 JAR 路径指定一个")
			}
			jar = candidate
		}
		if jar == "" {
			return rep, errors.New("JAR_ENTRY 需要包含 Main-Class 的 Java 8、17、21 或 25 兼容可执行 JAR")
		}
	}
	o.mark(5, "检查启动入口并收集发布文件")
	rep.StartClass, e = entryClass(jar, p.JVM())
	if e != nil {
		return rep, e
	}
	if p.Engine() == "quarkus" && strings.EqualFold(filepath.Base(jar), "quarkus-run.jar") {
		return rep, errors.New("QUARKUS 请使用独立 uber-jar，不能单独复制 fast-jar 的入口文件")
	}
	if !hit.Java {
		if e = copyOne(ctx, jar, filepath.Join(dest, "app.jar")); e != nil {
			return rep, e
		}
	}
	if e = inspectJar(filepath.Join(dest, "app.jar")); e != nil {
		return rep, e
	}
	return rep, nil
}
func entryClass(file string, v int) (string, error) {
	z, e := zip.OpenReader(file)
	if e != nil {
		return "", e
	}
	defer z.Close()
	main, required, e := detect.JarEntry(&z.Reader)
	if e != nil {
		return "", e
	}
	if required > v {
		return "", fmt.Errorf("JDK 启动类要求 Java %d，当前运行库为 %d", required, v)
	}
	return main, nil
}

var sensitive = regexp.MustCompile(`(?im)^\s*(?:[\w.-]+\.)?(?:password|passwd|secret|client-secret|access-key|api-key|private-key|login-password)\s*[:=][ \t]*([^\r\n]*)`)

func inspectJar(file string) error {
	z, e := zip.OpenReader(file)
	if e != nil {
		return e
	}
	defer z.Close()
	for _, f := range z.File {
		n := strings.ToLower(filepath.Base(f.Name))
		if strings.HasSuffix(n, ".p12") || strings.HasSuffix(n, ".key") || strings.HasSuffix(n, ".jks") {
			return errors.New("CONFIG JAR 包含私钥或密钥库，请移出后重建")
		}
		if !(strings.HasPrefix(n, "application") || strings.HasPrefix(n, "bootstrap")) || !(strings.HasSuffix(n, ".yml") || strings.HasSuffix(n, ".yaml") || strings.HasSuffix(n, ".properties")) {
			continue
		}
		if f.UncompressedSize64 > 2<<20 {
			return errors.New("CONFIG 配置文件超限")
		}
		rc, e := f.Open()
		if e != nil {
			return e
		}
		b, e := io.ReadAll(io.LimitReader(rc, 2<<20))
		rc.Close()
		if e != nil {
			return e
		}
		for _, m := range sensitive.FindAllSubmatch(b, -1) {
			value := strings.Trim(strings.TrimSpace(strings.SplitN(string(m[1]), "#", 2)[0]), "\"' ")
			if value != "" && !detect.ExampleSetting(value) && !regexp.MustCompile(`^\$\{[a-zA-Z_0-9.-]+:?\}$`).MatchString(value) {
				return fmt.Errorf("CONFIG %s 含固定敏感设置，请改为环境变量后重建", n)
			}
		}
	}
	return nil
}
