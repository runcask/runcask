package main

import (
	"context"
	"debug/pe"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runcask/internal/audit"
	"runcask/internal/build"
	"runcask/internal/jvm"
	"runcask/internal/probe"
	"runcask/internal/release"
	"runcask/internal/runtimefetch"
	"runtime"
	"slices"
	"strings"
	"time"
)

type check struct {
	Group, Label, Info string
	OK, Corrupt        bool
}

func regular(path string) bool {
	st, e := os.Stat(path)
	return e == nil && st.Mode().IsRegular() && st.Size() > 0
}
func pathWithinDir(path, dir, goos string) bool {
	if path == "" || dir == "" {
		return false
	}
	cleanPath := filepath.Clean(path)
	cleanDir := filepath.Clean(dir)
	if goos == "windows" {
		cleanPath = strings.ToLower(cleanPath)
		cleanDir = strings.ToLower(cleanDir)
	}
	return cleanPath == cleanDir || strings.HasPrefix(cleanPath, cleanDir+string(os.PathSeparator))
}
func checkPortableRuntime(c *check, item, portableDir, goos string) {
	if c.OK && !pathWithinDir(c.Info, portableDir, goos) {
		return
	}
	verr := runtimefetch.VerifyUnpackedForOS(context.Background(), item, portableDir, goos)
	if verr == nil || errors.Is(verr, runtimefetch.ErrNotInstalled) {
		return
	}
	c.OK = false
	c.Corrupt = true
	baseDir := portableDir
	switch item {
	case "win-mysql-preview":
		baseDir = filepath.Join(portableDir, "mysql84")
	case "win-cache-preview":
		baseDir = filepath.Join(portableDir, "garnet")
	case "postgresql":
		baseDir = filepath.Join(portableDir, "pg17")
	case "gradle":
		baseDir = filepath.Join(portableDir, "gradle-8.14.3")
	case "gradle9":
		baseDir = filepath.Join(portableDir, "gradle-9.2.1")
	}
	c.Info = baseDir + "（" + verr.Error() + "）"
}
func (s *studio) checks() []check { return s.checksFor(false) }
func (s *studio) checksFor(compiling bool) []check {
	var result []check
	tools := []string{}
	p := s.v.Book.current()
	scan := s.v.Scanned
	if scan == nil || p == nil {
		return nil
	}
	a := scan.Adapt
	if a == nil || a.WebScript != "" && a.WebScript != "static" {
		tools = append(tools, "node", a.Manager())
	}
	if scan.IsJava() {
		if a == nil || a.Tool == "maven" {
			tools = append(tools, "mvn")
		} else if a.Tool == "gradle" && (!a.Wrapper || !p.Online) {
			tools = append(tools, "gradle")
		}
	} else if scan.IsNode() {
		if !slices.Contains(tools, "node") {
			tools = append(tools, "node")
		}
		if a.NodeManager != "" && !slices.Contains(tools, a.NodeManager) {
			tools = append(tools, a.NodeManager)
		}
	}
	needJDK := scan.IsJava() && (a == nil || a.Tool != "jar")
	for _, svc := range scan.Services {
		if svc.Tool != "jar" {
			needJDK = true
		}
		name := ""
		if svc.Tool == "maven" {
			name = "mvn"
		} else if svc.Tool == "gradle" && (!svc.Wrapper || !p.Online) {
			name = "gradle"
		}
		if name != "" && !slices.Contains(tools, name) {
			tools = append(tools, name)
		}
	}
	if scan.IsPython() {
		pyExe := jvm.FindPython()
		info := pyExe
		if info == "" {
			info = "请安装 Python 3 并加入 PATH，再重新打开工作台"
		}
		result = append(result, check{"构建", "Python 3", info, pyExe != "", false})
	}
	if scan.UsesJDBC() {
		err := jvm.CheckDrivers(jvm.Portable(), scan.DBKind)
		msg := jvm.Portable()
		corrupt := false
		if err != nil {
			msg = err.Error()
			if strings.Contains(msg, "SHA256") {
				corrupt = true
			} else {
				for _, drv := range jvm.Drivers(scan.DBKind) {
					if _, lerr := os.Lstat(filepath.Join(jvm.Portable(), drv.Name)); lerr == nil {
						corrupt = true
						break
					}
				}
			}
		}
		result = append(result, check{"构建", "JDBC " + scan.DBKind, msg, err == nil, corrupt})
	}
	for _, name := range tools {
		binary := name
		if name == "gradle" {
			binary = jvm.Gradle(scan.JVM())
			if scan.JVM() >= 25 {
				name = "gradle9"
			}
		}
		p, e := exec.LookPath(binary)
		c := check{"构建", name, p, e == nil, false}
		if e != nil {
			c.Info = "请安装并加入 PATH，再重新打开工作台"
		}
		if name == "gradle" || name == "gradle9" {
			checkPortableRuntime(&c, name, jvm.Portable(), runtime.GOOS)
		}
		result = append(result, c)
	}
	files := []check{

		{"导出", "Windows 启动器", filepath.Join(s.base, "bin/studio.exe"), false, false},
		{"导出", "Windows 安装器", filepath.Join(s.base, "bin/setup-stub.exe"), false, false},
	}
	rt := scan
	if !compiling && !s.v.NeedsBuild && s.v.Runtime != nil {
		rt = s.v.Runtime
	}
	if needJDK {
		files = append(files, check{"构建", fmt.Sprintf("JDK %d", scan.JVM()), jvm.Bin(jvm.Home(scan.JVM(), s.cfg.JavaHome), "javac"), false, false})
	}
	if rt.IsJava() {
		files = append(files, check{"运行", fmt.Sprintf("Java %d", rt.JVM()), jvm.Bin(jvm.Home(rt.JVM(), s.cfg.JavaHome), "java"), false, false})
	} else if rt.IsPython() {
		pyExe := jvm.FindPython()
		info := pyExe
		if info == "" {
			info = "请安装 Python 3 并加入 PATH"
		}
		result = append(result, check{"运行", "Python 3", info, pyExe != "", false})
	} else if rt.IsNode() {
		nodeExe := jvm.FindNode()
		info := nodeExe
		if info == "" {
			info = "请安装 Node.js 并加入 PATH"
		}
		result = append(result, check{"运行", "Node.js", info, nodeExe != "", false})
	}
	mysql, cache := rt.MySQL(), rt.Adapt == nil || rt.Redis
	if rt.PostgreSQL() {
		pgHome := filepath.Join(jvm.Portable(), "pg17")
		pgBins := []string{"initdb", "postgres", "pg_ctl"}
		if !rt.IsJava() {
			pgBins = append(pgBins, "psql")
		}
		for _, exe := range pgBins {
			files = append(files, check{"运行", "PostgreSQL 17", jvm.Bin(pgHome, exe), false, false})
		}
		files = append(files, check{"导出", "pg17-windows.txz", filepath.Join(jvm.Portable(), "pg17-windows.txz"), false, false})
	}
	if mysql {
		for _, name := range []string{"mysql", "mysqld"} {
			files = append(files, check{"运行", name, jvm.Bin(s.cfg.MySQLHome, name), false, false})
		}
	}
	if cache {
		cacheLabel := "Redis"
		if runtime.GOOS == "windows" {
			cacheLabel = "Garnet 缓存"
		}
		files = append(files, check{"运行", cacheLabel, s.cfg.Cache, false, false})
	}
	if rt.IsJava() {
		jre := jvm.Windows(filepath.Join(s.base, "Windows-C2C/deps"), rt.JVM())
		files = append(files, check{"导出", filepath.Base(jre), jre, false, false})
	}
	var deps []string
	if mysql || p.Full {
		deps = append(deps, "mysql.zip")
	}
	if cache || p.Full {
		deps = append(deps, "dotnet.zip", "win-x64-based-readytorun.zip")
	}
	for _, n := range deps {
		files = append(files, check{"导出", n, filepath.Join(s.base, "Windows-C2C/deps", n), false, false})
	}
	if !compiling {
		s.v.Estimate = s.estimate(*rt, p.Full)
	}
	for _, c := range files {
		c.OK = regular(c.Info)
		if c.Group == "导出" {
			switch c.Label {
			case "Windows 启动器", "Windows 安装器":
				if c.OK {
					f, err := pe.Open(c.Info)
					if err != nil {
						c.OK = false
						c.Corrupt = true
						c.Info += "（不是有效的 Windows 可执行文件）"
					} else {
						okArch := f.Machine == pe.IMAGE_FILE_MACHINE_AMD64
						f.Close()
						if !okArch {
							c.OK = false
							c.Corrupt = true
							c.Info += "（架构非 Windows x64）"
						}
					}
				}
			case "jre.zip", "jre8.zip", "jre21.zip", "jre25.zip", "mysql.zip", "dotnet.zip", "win-x64-based-readytorun.zip":
				if err := probe.VerifyRuntimeArchive(c.Info, c.Label); err != nil {
					c.OK = false
					if !os.IsNotExist(err) {
						c.Corrupt = true
						c.Info += "（" + err.Error() + "）"
					}
				}
			case "pg17-windows.txz":
				if err := release.VerifyPGArchive(c.Info); err != nil {
					c.OK = false
					if !os.IsNotExist(err) {
						c.Corrupt = true
						c.Info += "（" + err.Error() + "）"
					}
				}
			}
		} else {
			c.OK = executable(c.Info)
			switch c.Label {
			case "PostgreSQL 17":
				checkPortableRuntime(&c, "postgresql", jvm.Portable(), runtime.GOOS)
			case "mysql", "mysqld":
				if runtime.GOOS == "windows" {
					checkPortableRuntime(&c, "win-mysql-preview", jvm.Portable(), runtime.GOOS)
				}
			case "Garnet 缓存", "Redis":
				if runtime.GOOS == "windows" {
					checkPortableRuntime(&c, "win-cache-preview", jvm.Portable(), runtime.GOOS)
				}
			}
		}
		if strings.HasPrefix(c.Label, "JDK ") {
			c.OK = c.OK && jvm.Matches(filepath.Dir(filepath.Dir(c.Info)), scan.JVM())
		}
		if strings.HasPrefix(c.Label, "Java ") {
			c.OK = c.OK && jvm.Matches(filepath.Dir(filepath.Dir(c.Info)), rt.JVM())
		}
		result = append(result, c)
	}
	if !compiling {
		need := result
		if !s.v.NeedsBuild && s.v.Runtime != nil {
			need = append(slices.Clone(result), s.checksFor(true)...)
		}
		nativeJDK := runtime.GOOS == "darwin" && (runtime.GOARCH == "arm64" || runtime.GOARCH == "amd64")
		s.v.Install = repairPlan(need, nativeJDK)
		s.v.CorruptInstall = corruptRepairPlan(need, nativeJDK)
	}
	return result
}
func remedy(err error) string {
	msg := err.Error()
	for _, r := range [][2]string{
		{"PYTHON", "请检查本机 Python 3 与依赖配置（含 requirements.txt 时可勾选允许联网下载依赖）。"}, {"NODE", "请检查本机 Node.js 与 package.json 配置（含第三方依赖时可勾选允许联网下载依赖）。"}, {"SQLITE", "请检查 SQLite 初始化脚本语法，以及本机 Python 3 或 sqlite3 工具。"}, {"POSTGRES", "请检查 PostgreSQL 17 运行库、数据库目录和运行标记，勿直接删除数据。"}, {"SIGN", "请按使用说明核对签名工具、证书和证书链。签名失败时不会自动发布未签名版本。"}, {"SERVICES", "请检查 runcask.json 中的目录、依赖顺序、路由和健康检查路径。"}, {"JDBC", "请核对数据库类型、SQL 方言和驱动版本，再试导入。"}, {"SENSITIVE", "移除固定凭据和生产配置，在项目设置中改用环境变量。请重新构建，旧演示版也需从源码重建。"}, {"EXPORT_CHECK", "请定位原文件核对导出记录，必要时重新导出到新文件。旧文件保持原样。"}, {"JDK", "打开项目设置核对运行库，必要时运行 bash tools/java-runtimes.sh。"}, {"QUARKUS", "请选择源码构建，或提供独立的 runner JAR。"}, {"NPM_CI", "缓存不完整时，可在项目设置中允许联网下载，再重新构建。"},
		{"MAVEN", "确认 Maven 使用所选的 JDK。首次构建或切换镜像后可允许下载缺失依赖。"},
		{"GRADLE", "检查 Gradle、所选 JDK 和启动模块。使用 Wrapper 时请允许下载依赖。"}, {"JAR", "需要与所选 Java 版本兼容的独立可执行 JAR。"}, {"VITE", "检查前端目录中的构建脚本和源码引用。"},
		{"SQL", "核对 SQL 路径、库名和导入顺序。请勿向原库导入。"},
		{"MYSQL", "查看独立数据库目录、剩余空间及 MySQL 8.4 运行库。请保留原数据。"},
		{"JAVA", "检查所选 Java 版本和应用配置，确认服务启动时系统内存充足。"},
		{"CACHE", "请检查缓存运行库及 Lua 支持。"},
		{"SHA256", "重新准备提示的离线组件，保留原有安装包。"},
		{"DISK", "请释放输出磁盘空间，再点环境检查中的重新检查。项目和历史备份会保留。"}, {"no space", "磁盘空间不足。请先腾出空间，保留当前数据和备份。"},
		{"CONFIG", "检查 application 配置，移除固定凭据，再从源码重新构建。"},
		{"HASH", "产物已变化，请重新构建后导出。"},
		{"RUNTIME", "请检查运行环境以及文件路径。"},
	} {
		if strings.Contains(msg, r[0]) {
			return r[1]
		}
	}
	return "请查看运行日志中的失败阶段，按提示处理后重试。"
}
func (s *studio) progress(step int, label string) {
	s.Lock()
	defer s.Unlock()
	s.v.Step = step
	s.v.Stage = label
	s.noteLocked(label)
}
func (s *studio) produce(ctx context.Context, action, id string) error {
	return s.produceMode(ctx, action, id, false)
}
func (s *studio) produceMode(ctx context.Context, action, id string, sign bool) error {
	if sign && !release.SigningReady() {
		return errors.New("SIGN 未配置签名证书和签名工具")
	}
	compiling := action == "build" || action == "publish"
	s.Lock()
	c := s.v.Book.copy()
	p := c.current()
	if compiling || action == "scan" {
		s.refreshBuild()
		s.inspect()
	} else {
		s.v.Checks = s.checks()
	}
	ready := s.v.Scanned != nil && s.v.Scanned.Ready()
	checks := s.v.Checks
	scan := s.v.Scanned
	bundle := s.cfg.Bundle
	if compiling {
		checks = s.checksFor(true)
	}
	s.Unlock()
	if action != "export" && !ready {
		return errors.New("项目结构暂不支持，请查看源码检查结果")
	}
	if action == "scan" {
		s.note("扫描完成。已构建版本保持不变，更新源码需重新构建")
		return nil
	}
	for _, v := range checks {
		if !v.OK && ((v.Group == "构建" && compiling) || (v.Group == "导出" && action != "build")) {
			return fmt.Errorf("缺少 %s，请在环境检查中查看路径", v.Label)
		}
	}
	// A rebuild can target different runtimes than the saved bundle.
	if action == "publish" {
		minimum := release.Measure(filepath.Join(s.base, "bin"), filepath.Join(s.base, "Windows-C2C/deps"), "", s.output, *scan, p.Full)
		if e := minimum.Check(); e != nil {
			return e
		}
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	if e := os.MkdirAll(s.output, 0700); e != nil {
		return e
	}
	stamp := time.Now().Format("20060102-150405") + "-" + fmt.Sprintf("%06d", time.Now().Nanosecond()/1000)
	offset := 0
	if compiling {
		name := "build-" + p.ID + "-" + stamp
		dest := filepath.Join(s.output, name)
		stage, e := os.MkdirTemp(s.output, ".build-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(stage)
		candidate := filepath.Join(stage, "bundle")
		previous := ""
		if p.BuildDigest != "" && !strings.HasPrefix(id, "full-") && !p.Pending {
			previous = bundle
		}
		rep, e := build.Run(ctx, p.Source, candidate, build.Options{Previous: previous, Expected: p.BuildDigest, Choices: p.Choices, Central: p.Central, Offline: !strings.HasSuffix(id, "online"), Official: true, Progress: s.progress, LogFile: s.diagLogPath()})
		if e != nil {
			return e
		}
		s.progress(6, "检查敏感信息和启动条件，生成报告")
		risk, e := audit.Scan(ctx, candidate, false)
		if e != nil {
			return e
		}
		s.Lock()
		s.v.Risk = &risk
		s.v.RiskScope = "本次构建"
		s.Unlock()
		if e = risk.Check(); e != nil {
			return e
		}
		p.BuildDigest, e = release.HashContext(ctx, filepath.Join(candidate, "manifest.json"))
		if e != nil {
			return e
		}
		p.Reused = rep.Reused
		if e = validateBuild(ctx, candidate); e != nil {
			return e
		}
		if e = ctx.Err(); e != nil {
			return e
		}
		if _, e = os.Lstat(dest); !os.IsNotExist(e) {
			return errors.New("构建目录已存在，已保留原文件")
		}
		if e = os.Link(candidate+".html", dest+".html"); e != nil {
			return e
		}
		if e = os.Rename(candidate, dest); e != nil {
			os.Remove(dest + ".html")
			return e
		}
		p.Build = name
		p.remember(dest)
		p.Pending = false
		s.Lock()
		if e = s.save(c); e != nil {
			s.Unlock()
			return fmt.Errorf("构建已生成在 %s，项目记录保存失败，仍使用原版本。%w", dest, e)
		}
		s.v.Book = c
		s.v.Last = dest
		s.cfg.Bundle = dest
		bundle = dest
		s.v.Payload = dest
		s.v.NeedsBuild = false
		s.loadRuntime()
		s.v.Checks = s.checks()
		s.v.Orphans = s.scanOrphans()
		if len(rep.Reused) > 0 {
			s.noteLocked("增量复用 " + strings.Join(rep.Reused, "、"))
		}
		s.noteLocked("新版本已保存，下次打开可继续使用")
		s.Unlock()
		if action == "build" {
			return nil
		}
		offset = 6
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	if action == "exportMacOS" {
		name := p.Title + "-" + p.Version + "-" + stamp + "-macOS.zip"
		dest := filepath.Join(s.output, name)
		jreDir := ""
		if p.Full && runtime.GOOS == "darwin" {
			if rt, err := build.ProjectAt(bundle); err == nil && rt.IsJava() {
				if h := jvm.Home(rt.JVM(), s.cfg.JavaHome); jvm.Matches(h, rt.JVM()) {
					jreDir = h
				}
			}
		}
		if e := release.PublishMacOS(ctx, filepath.Join(s.base, "bin"), bundle, dest, p.Product, p.Icon, jreDir, func(step int, label string) { s.progress(offset+step, label) }); e != nil {
			return e
		}
		b, e := os.ReadFile(dest + ".sha256")
		if e != nil {
			return fmt.Errorf("EXPORT_CHECK macOS 应用包已生成，无法读取校验文件。%w", e)
		}
		sum, suffix, ok := strings.Cut(string(b), "  ")
		if _, err := hex.DecodeString(sum); !ok || err != nil || len(sum) != 64 || suffix != name+"\n" {
			return errors.New("EXPORT_CHECK macOS 应用包已生成，校验文件已变化，未写入导出记录")
		}
		st, e := os.Stat(dest)
		if e != nil {
			return e
		}
		c = c.copy()
		p = c.current()
		s.Lock()
		pubStatus := s.loadPublication()
		p.Exports = append([]artifact{{Name: name, Digest: sum, Bytes: st.Size(), When: time.Now().Format("2006-01-02 15:04")}}, slices.Clone(p.Exports)...)
		p.Exports = pruneMissingExportsStatus(p.Exports, s.output, pubStatus)
		if e = s.save(c); e != nil {
			s.Unlock()
			return fmt.Errorf("macOS 应用包已生成，记录保存失败 %w", e)
		}
		s.v.Book = c
		s.v.Last = dest
		s.v.Orphans = s.scanOrphans()
		s.noteLocked("macOS 独立应用包和校验文件已生成")
		s.Unlock()
		return nil
	}
	name := p.Title + "-" + p.Version + "-" + stamp + "-Setup.exe"
	dest := filepath.Join(s.output, name)
	if e := release.PublishWithSigning(ctx, filepath.Join(s.base, "bin"), bundle, filepath.Join(s.base, "Windows-C2C/deps"), dest, p.Product, p.Icon, p.Full, sign, func(step int, label string) { s.progress(offset+step, label) }); e != nil {
		return e
	}
	b, e := os.ReadFile(dest + ".sha256")
	if e != nil {
		return fmt.Errorf("EXPORT_CHECK 安装包已生成，无法读取校验文件。%w", e)
	}
	sum, suffix, ok := strings.Cut(string(b), "  ")
	if _, err := hex.DecodeString(sum); !ok || err != nil || len(sum) != 64 || suffix != name+"\n" {
		return errors.New("EXPORT_CHECK 安装包已生成，校验文件已变化，未写入导出记录")
	}
	st, e := os.Stat(dest)
	if e != nil {
		return e
	}
	c = c.copy()
	p = c.current()
	s.Lock()
	pubStatus := s.loadPublication()
	p.Exports = append([]artifact{{Compressed: release.CompressionSavings(dest), Signed: sign, Name: name, Digest: sum, Bytes: st.Size(), When: time.Now().Format("2006-01-02 15:04")}}, slices.Clone(p.Exports)...)
	p.Exports = pruneMissingExportsStatus(p.Exports, s.output, pubStatus)
	if e = s.save(c); e != nil {
		s.Unlock()
		return fmt.Errorf("安装包已生成，记录保存失败 %w", e)
	}
	s.v.Book = c
	s.v.Last = dest
	s.v.Orphans = s.scanOrphans()
	s.noteLocked("安装包和校验文件已生成")
	s.Unlock()
	return nil
}

// Only prune old export entries whose files are already missing on disk so existing files are never orphaned.
func pruneMissingExports(list []artifact, output, published string) []artifact {
	var pub *publication
	if published != "" {
		pub = &publication{File: published}
	}
	return pruneMissingExportsStatus(list, output, pubStatusFromPub(pub))
}

func pruneMissingExportsStatus(list []artifact, output string, pub publicationStatus) []artifact {
	for i := len(list) - 1; i >= 3; i-- {
		if pub.protects(output, list[i].Name) {
			continue
		}
		if _, err := os.Lstat(filepath.Join(output, list[i].Name)); os.IsNotExist(err) {
			list = slices.Delete(list, i, i+1)
		}
	}
	return list
}
func validateBuild(ctx context.Context, dest string) error {
	if e := probe.ValidateContext(ctx, dest); e != nil {
		return e
	}
	if e := build.CheckSettings(dest); e != nil {
		return e
	}
	f, e := os.OpenFile(dest+".html", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	return errors.Join(build.HTMLContext(ctx, f, dest), f.Close())
}
