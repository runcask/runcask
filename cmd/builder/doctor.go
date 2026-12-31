package main

import (
	"context"
	"debug/pe"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runcask/internal/detect"
	"runcask/internal/jvm"
	"runcask/internal/probe"
	"runcask/internal/release"
	"runcask/internal/runtimefetch"
	"runtime"
	"slices"
	"strings"
)

type doctorItem struct {
	Group  string `json:"group"`
	Name   string `json:"name"`
	Path   string `json:"path,omitempty"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
	Fix    string `json:"fix,omitempty"`
}

type doctorReport struct {
	Version string       `json:"version"`
	Project string       `json:"project,omitempty"`
	Ready   bool         `json:"ready"`
	Checks  []doctorItem `json:"checks"`
}

func executableFile(path string) bool {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	if runtime.GOOS == "windows" {
		return st.Size() > 0
	}
	return st.Mode().Perm()&0111 != 0
}

func doctorDepsCmd(item string, backupCorrupt bool) string {
	if runtime.GOOS == "windows" {
		if backupCorrupt {
			return `bin\runcask.exe deps -backup-corrupt ` + item
		}
		return `bin\runcask.exe deps ` + item
	}
	switch item {
	case "postgresql", "gradle", "gradle9":
		if backupCorrupt {
			return "bin/runcask deps -backup-corrupt " + item
		}
		return "bin/runcask deps " + item
	case "jre.zip", "mysql.zip", "dotnet.zip", "win-x64-based-readytorun.zip":
		if backupCorrupt {
			return "bash tools/windows-deps.sh --backup-corrupt " + item
		}
		return "bash tools/windows-deps.sh " + item
	case "jre8.zip", "jre21.zip", "jre25.zip", "jdk8", "jdk21", "jdk25":
		if backupCorrupt {
			return "P2A_BACKUP_CORRUPT=1 bash tools/java-runtimes.sh " + item
		}
		return "bash tools/java-runtimes.sh " + item
	default:
		if backupCorrupt {
			return "P2A_BACKUP_CORRUPT=1 bash tools/portable.sh " + item
		}
		return "bash tools/portable.sh " + item
	}
}

func checkAMD64PE(path string) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() == 0 {
		return fmt.Errorf("不是有效的可执行文件")
	}
	f, err := pe.Open(path)
	if err != nil {
		return fmt.Errorf("不是有效的 Windows PE 文件（%v）", err)
	}
	defer f.Close()
	if f.Machine != pe.IMAGE_FILE_MACHINE_AMD64 {
		return fmt.Errorf("架构非 Windows x64")
	}
	return nil
}

func runDoctor(args []string) int {
	opts := flag.NewFlagSet("doctor", flag.ContinueOnError)
	var choices detect.Choices
	opts.StringVar(&choices.JVM, "java", "", "8、17、21、25，默认自动识别")
	opts.StringVar(&choices.Framework, "framework", "", "spring、quarkus、micronaut、http、fastapi、flask、django、python、express、nestjs、nextjs、fastify 或 node")
	opts.StringVar(&choices.Backend, "backend", "", "后端目录")
	opts.StringVar(&choices.Module, "module", "", "启动模块")
	opts.StringVar(&choices.Frontend, "frontend", "", "前端目录或 none")
	opts.StringVar(&choices.Jar, "jar", "", "可执行 JAR")
	opts.StringVar(&choices.DB, "db", "", "mysql、postgresql、sqlite、h2 或 none")
	opts.StringVar(&choices.Database, "database", "", "数据库名")
	opts.StringVar(&choices.SQL, "sql", "", "按行分隔 SQL 文件")
	opts.StringVar(&choices.Cache, "cache", "", "on 或 off")
	opts.StringVar(&choices.API, "api", "", "接口前缀")
	opts.StringVar(&choices.Entry, "entry", "", "首页路径")
	opts.StringVar(&choices.Prefix, "prefix", "", "strip 或 keep")
	depsDir := opts.String("deps", "Windows-C2C/deps", "Windows 离线运行库目录")
	binDir := opts.String("bin", "bin", "Runcask 二进制目录")
	full := opts.Bool("full", false, "检查全部 Windows 离线运行库（含 MySQL / .NET / Garnet）")
	online := opts.Bool("online", false, "允许联网下载依赖（启用匹配当前系统的 Gradle Wrapper）")
	machine := opts.Bool("json", false, "JSON 输出")
	if opts.Parse(args) != nil || opts.NArg() > 1 {
		fmt.Fprintln(os.Stderr, "用法: runcask doctor [-deps Windows-C2C/deps] [-bin bin] [-full] [-json] [项目选项...] [项目根目录]")
		return 2
	}

	report := doctorReport{Version: detect.ToolVersion, Ready: true}
	add := func(group, name, path string, ok bool, detail, fix string) {
		if !ok {
			report.Ready = false
		}
		report.Checks = append(report.Checks, doctorItem{Group: group, Name: name, Path: path, OK: ok, Detail: detail, Fix: fix})
	}

	checkPreview := func(item, name, dir string, optional bool) {
		home := jvm.Portable()
		checkPath := filepath.Join(home, dir)
		err := runtimefetch.VerifyUnpacked(context.Background(), item, home)
		missing := errors.Is(err, runtimefetch.ErrNotInstalled)
		detail := ""
		if err != nil && !missing {
			detail = err.Error()
		}
		fix := doctorDepsCmd(item, err != nil && !missing)
		if missing && optional {
			// Existing system installations can supply MySQL and Redis. Do not
			// make a portable runtime a prerequisite for an export-only workflow.
			report.Checks = append(report.Checks, doctorItem{Group: "可选运行库", Name: name, Path: checkPath, Fix: "本机预览需要相应服务，可安装便携组件 " + fix})
			return
		}
		add("运行", name, checkPath, err == nil, detail, fix)
	}

	// Windows stub & launcher binaries built by tools/build-desktop.sh (verify PE AMD64 integrity)
	buildHint := "bash tools/build-desktop.sh"
	if runtime.GOOS == "windows" {
		buildHint = `.\tools\build-windows.ps1`
	}
	for _, exe := range []string{"studio.exe", "setup-stub.exe"} {
		p := filepath.Join(*binDir, exe)
		err := checkAMD64PE(p)
		detail := ""
		if err != nil && !os.IsNotExist(err) {
			detail = err.Error()
		}
		add("打包", exe, p, err == nil, detail, buildHint)
	}

	checkWinDep := func(name string) {
		p := filepath.Join(*depsDir, name)
		err := probe.VerifyRuntimeArchive(p, name)
		detail := ""
		fix := doctorDepsCmd(name, false)
		if err != nil && !os.IsNotExist(err) {
			detail = err.Error()
			fix = doctorDepsCmd(name, true)
		}
		add("Windows 运行库", name, p, err == nil, detail, fix)
	}
	checkWinJRE := func(ver int) {
		p := jvm.Windows(*depsDir, ver)
		name := filepath.Base(p)
		err := probe.VerifyRuntimeArchive(p, name)
		detail := ""
		corrupt := err != nil && !os.IsNotExist(err)
		if corrupt {
			detail = err.Error()
		}
		add("Windows 运行库", name, p, err == nil, detail, doctorDepsCmd(name, corrupt))
	}
	checkLocalJDK := func(ver int, needJavac bool) {
		home := jvm.Home(ver, "")
		binName := "java"
		label := fmt.Sprintf("Java %d", ver)
		if needJavac {
			binName = "javac"
			label = fmt.Sprintf("JDK %d", ver)
		}
		p := jvm.Bin(home, binName)
		ok := executableFile(p) && jvm.Matches(home, ver)
		fix := doctorDepsCmd(fmt.Sprintf("jdk%d", ver), false)
		if runtime.GOOS == "windows" {
			fix = fmt.Sprintf("请安装 JDK %d 并配置 JAVA_HOME 或 P2A_JAVA%d（如 winget install EclipseAdoptium.Temurin.%d.JDK）", ver, ver, ver)
		} else if ver == 17 {
			fix = "brew install openjdk@17（或设置 JAVA_HOME / P2A_JAVA）"
		}
		add("构建", label, p, ok, "", fix)
	}

	if opts.NArg() == 0 {
		checkLocalJDK(17, true)
		checkWinJRE(17)
		if *full {
			for _, dep := range []string{"mysql.zip", "dotnet.zip", "win-x64-based-readytorun.zip"} {
				checkWinDep(dep)
			}
		} else {
			for _, dep := range []string{"mysql.zip", "dotnet.zip", "win-x64-based-readytorun.zip"} {
				p := filepath.Join(*depsDir, dep)
				err := probe.VerifyRuntimeArchive(p, dep)
				if err == nil {
					add("Windows 运行库", dep, p, true, "", "")
				} else if !os.IsNotExist(err) {
					// File exists on disk but is corrupt/mismatched -> report as non-ready error!
					add("Windows 运行库", dep, p, false, err.Error(), doctorDepsCmd(dep, true))
				} else {
					report.Checks = append(report.Checks, doctorItem{
						Group: "可选运行库",
						Name:  dep,
						Path:  p,
						OK:    false,
						Fix:   "仅 MySQL / Redis 项目或分发包需要：" + doctorDepsCmd(dep, false),
					})
				}
			}
		}
	} else {
		root := opts.Arg(0)
		report.Project = root
		p := detect.Inspect(root, choices)
		if !p.Ready() {
			for _, f := range p.Findings {
				if f.Level == "error" {
					add("项目检查", f.Code, f.File, false, "", f.Message)
				}
			}
		} else {
			a := p.Adapt
			needJDK := p.IsJava() && (a == nil || a.Tool != "jar")
			var tools []string
			if a == nil || (a.WebScript != "" && a.WebScript != "static") {
				tools = append(tools, "node", a.Manager())
			}
			if p.IsJava() {
				if a == nil || a.Tool == "maven" {
					tools = append(tools, "mvn")
				} else if a.Tool == "gradle" && (!a.Wrapper || !*online) {
					tools = append(tools, "gradle")
				}
			} else if p.IsPython() {
				pyExe := jvm.FindPython()
				fix := "brew install python"
				if runtime.GOOS == "windows" {
					fix = "请安装 Python 3 并加入系统 PATH（如 winget install Python.Python.3.12）"
				}
				add("构建", "Python 3", pyExe, pyExe != "", "", fix)
			} else if p.IsNode() {
				if !slices.Contains(tools, "node") {
					tools = append(tools, "node")
				}
				if a.NodeManager != "" && !slices.Contains(tools, a.NodeManager) {
					tools = append(tools, a.NodeManager)
				}
			}
			for _, svc := range p.Services {
				if svc.Tool != "jar" {
					needJDK = true
				}
				if svc.Tool == "maven" && !slices.Contains(tools, "mvn") {
					tools = append(tools, "mvn")
				}
				if svc.Tool == "gradle" && (!svc.Wrapper || !*online) && !slices.Contains(tools, "gradle") {
					tools = append(tools, "gradle")
				}
			}
			if p.IsJava() {
				checkLocalJDK(p.JVM(), needJDK)
			}
			for _, tool := range tools {
				bin := jvm.ResolveTool(tool)
				fix := "brew install " + tool
				if runtime.GOOS == "windows" {
					fix = "请安装 " + tool + " 并加入系统 PATH"
				}
				if tool == "gradle" {
					bin = jvm.Gradle(p.JVM())
					if p.JVM() >= 25 {
						tool = "gradle9"
					}
					fix = doctorDepsCmd(tool, false)
				} else if tool == "mvn" && runtime.GOOS != "windows" {
					fix = "brew install maven"
				} else if tool == "npm" && runtime.GOOS != "windows" {
					fix = "brew install node"
				}
				found, err := exec.LookPath(bin)
				detail := ""
				ok := err == nil
				if tool == "gradle" || tool == "gradle9" {
					if verr := runtimefetch.VerifyUnpacked(context.Background(), tool, jvm.Portable()); verr != nil && !errors.Is(verr, runtimefetch.ErrNotInstalled) {
						portablePrefix := filepath.Clean(jvm.Portable()) + string(os.PathSeparator)
						if !ok || strings.HasPrefix(filepath.Clean(found), portablePrefix) {
							ok = false
							detail = verr.Error()
							fix = doctorDepsCmd(tool, true)
							if found == "" {
								found = jvm.Portable()
							}
						}
					}
				}
				add("构建", tool, found, ok, detail, fix)
			}
			if p.UsesJDBC() {
				err := jvm.CheckDrivers(jvm.Portable(), p.DBKind)
				detail := ""
				corrupt := false
				if err != nil {
					detail = err.Error()
					corrupt = strings.Contains(detail, "SHA256")
					if !corrupt {
						for _, drv := range jvm.Drivers(p.DBKind) {
							if _, lerr := os.Lstat(filepath.Join(jvm.Portable(), drv.Name)); lerr == nil {
								corrupt = true
								break
							}
						}
					}
				}
				add("构建", "JDBC "+p.DBKind, jvm.Portable(), err == nil, detail, doctorDepsCmd(p.DBKind, corrupt))
			}
			if p.PostgreSQL() {
				pgWin := filepath.Join(jvm.Portable(), "pg17-windows.txz")
				err := release.VerifyPGArchive(pgWin)
				detail := ""
				corrupt := err != nil && !os.IsNotExist(err)
				if corrupt {
					detail = err.Error()
				}
				add("Windows 运行库", "pg17-windows.txz", pgWin, err == nil, detail, doctorDepsCmd("postgresql", corrupt))
				if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
					checkPreview("postgresql", "PostgreSQL 17", "pg17", false)
				}
			}
			if p.IsJava() {
				checkWinJRE(p.JVM())
			}
			if *full || p.MySQL() {
				checkWinDep("mysql.zip")
				if runtime.GOOS == "windows" {
					checkPreview("win-mysql-preview", "MySQL 8.4 预览库", "mysql84", true)
				}
			}
			if *full || p.Adapt == nil || p.Redis {
				checkWinDep("dotnet.zip")
				checkWinDep("win-x64-based-readytorun.zip")
				if runtime.GOOS == "windows" {
					checkPreview("win-cache-preview", "Garnet 缓存预览库", "garnet", true)
				}
			}
		}
	}

	if *machine {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(report)
	} else {
		fmt.Printf("Runcask %s · 环境检查", report.Version)
		if report.Project != "" {
			fmt.Printf("（%s）", report.Project)
		}
		fmt.Println()
		var fixes []string
		for _, item := range report.Checks {
			status := "OK"
			if !item.OK {
				switch {
				case item.Group == "可选运行库":
					status = "OPTIONAL"
				case item.Detail != "":
					status = "CORRUPT"
				default:
					status = "MISSING"
				}
			}
			fmt.Printf("[%s] %-14s %-28s %s\n", status, item.Group, item.Name, item.Path)
			if item.Detail != "" {
				fmt.Printf("          原因: %s\n", item.Detail)
			}
			if !item.OK && item.Fix != "" {
				if item.Group == "可选运行库" {
					fmt.Printf("          说明: %s\n", item.Fix)
				} else {
					fmt.Printf("          准备: %s\n", item.Fix)
					if !slices.Contains(fixes, item.Fix) {
						fixes = append(fixes, item.Fix)
					}
				}
			}
		}
		if report.Ready {
			fmt.Println("环境就绪，可以开始构建和打包。")
		} else {
			fmt.Println("\n请先补齐或修复异常组件，例如：")
			for _, f := range fixes {
				if !strings.Contains(f, "：") {
					fmt.Printf("  %s\n", f)
				}
			}
		}
	}
	if !report.Ready {
		return 1
	}
	return 0
}
