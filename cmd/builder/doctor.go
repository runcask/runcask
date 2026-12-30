package main

import (
	"debug/pe"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runcask/internal/detect"
	"runcask/internal/jvm"
	"runcask/internal/probe"
	"runcask/internal/release"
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
	return err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0111 != 0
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
	opts.StringVar(&choices.Framework, "framework", "", "spring、quarkus、micronaut 或 http")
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

	// Windows stub & launcher binaries built by tools/build-desktop.sh (verify PE AMD64 integrity)
	for _, exe := range []string{"studio.exe", "setup-stub.exe"} {
		p := filepath.Join(*binDir, exe)
		err := checkAMD64PE(p)
		detail := ""
		if err != nil && !os.IsNotExist(err) {
			detail = err.Error()
		}
		add("打包", exe, p, err == nil, detail, "bash tools/build-desktop.sh")
	}

	checkWinDep := func(name string) {
		p := filepath.Join(*depsDir, name)
		err := probe.VerifyRuntimeArchive(p, name)
		detail := ""
		fix := "bash tools/windows-deps.sh " + name
		if err != nil && !os.IsNotExist(err) {
			detail = err.Error()
			fix = "bash tools/windows-deps.sh --backup-corrupt " + name
		}
		add("Windows 运行库", name, p, err == nil, detail, fix)
	}
	checkWinJRE := func(ver int) {
		p := jvm.Windows(*depsDir, ver)
		name := filepath.Base(p)
		err := probe.VerifyRuntimeArchive(p, name)
		detail := ""
		fix := "bash tools/windows-deps.sh jre.zip"
		if ver != 17 {
			fix = fmt.Sprintf("bash tools/java-runtimes.sh jre%d.zip", ver)
		}
		if err != nil && !os.IsNotExist(err) {
			detail = err.Error()
			if ver == 17 {
				fix = "bash tools/windows-deps.sh --backup-corrupt jre.zip"
			} else {
				fix = fmt.Sprintf("P2A_BACKUP_CORRUPT=1 bash tools/java-runtimes.sh jre%d.zip", ver)
			}
		}
		add("Windows 运行库", name, p, err == nil, detail, fix)
	}
	checkLocalJDK := func(ver int, needJavac bool) {
		home := jvm.Home(ver, "")
		binName := "java"
		label := fmt.Sprintf("Java %d", ver)
		if needJavac {
			binName = "javac"
			label = fmt.Sprintf("JDK %d", ver)
		}
		p := filepath.Join(home, "bin", binName)
		ok := executableFile(p) && jvm.Matches(home, ver)
		fix := fmt.Sprintf("bash tools/java-runtimes.sh jdk%d", ver)
		if ver == 17 {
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
					add("Windows 运行库", dep, p, false, err.Error(), "bash tools/windows-deps.sh --backup-corrupt "+dep)
				} else {
					report.Checks = append(report.Checks, doctorItem{
						Group: "可选运行库",
						Name:  dep,
						Path:  p,
						OK:    false,
						Fix:   "仅 MySQL / Redis 项目或 Mac 分发包需要：bash tools/windows-deps.sh " + dep,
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
			needJDK := a == nil || a.Tool != "jar"
			var tools []string
			if a == nil || (a.WebScript != "" && a.WebScript != "static") {
				tools = append(tools, "node", a.Manager())
			}
			if a == nil || a.Tool == "maven" {
				tools = append(tools, "mvn")
			} else if a.Tool == "gradle" {
				tools = append(tools, "gradle")
			}
			for _, svc := range p.Services {
				if svc.Tool != "jar" {
					needJDK = true
				}
				if svc.Tool == "maven" && !slices.Contains(tools, "mvn") {
					tools = append(tools, "mvn")
				}
				if svc.Tool == "gradle" && !slices.Contains(tools, "gradle") {
					tools = append(tools, "gradle")
				}
			}
			checkLocalJDK(p.JVM(), needJDK)
			for _, tool := range tools {
				bin := tool
				fix := "brew install " + tool
				if tool == "gradle" {
					bin = jvm.Gradle(p.JVM())
					if p.JVM() >= 25 {
						tool = "gradle9"
					}
					fix = "bash tools/portable.sh " + tool
				} else if tool == "mvn" {
					fix = "brew install maven"
				} else if tool == "npm" {
					fix = "brew install node"
				}
				found, err := exec.LookPath(bin)
				add("构建", tool, found, err == nil, "", fix)
			}
			if p.UsesJDBC() {
				err := jvm.CheckDrivers(jvm.Portable(), p.DBKind)
				detail := ""
				fix := "bash tools/portable.sh " + p.DBKind
				if err != nil {
					detail = err.Error()
					corrupt := strings.Contains(detail, "SHA256")
					if !corrupt {
						for _, drv := range jvm.Drivers(p.DBKind) {
							if _, lerr := os.Lstat(filepath.Join(jvm.Portable(), drv.Name)); lerr == nil {
								corrupt = true
								break
							}
						}
					}
					if corrupt {
						fix = "P2A_BACKUP_CORRUPT=1 bash tools/portable.sh " + p.DBKind
					}
				}
				add("构建", "JDBC "+p.DBKind, jvm.Portable(), err == nil, detail, fix)
			}
			if p.PostgreSQL() {
				pgWin := filepath.Join(jvm.Portable(), "pg17-windows.txz")
				err := release.VerifyPGArchive(pgWin)
				detail := ""
				fix := "bash tools/portable.sh postgresql"
				if err != nil && !os.IsNotExist(err) {
					detail = err.Error()
					fix = "P2A_BACKUP_CORRUPT=1 bash tools/portable.sh postgresql"
				}
				add("Windows 运行库", "pg17-windows.txz", pgWin, err == nil, detail, fix)
			}
			checkWinJRE(p.JVM())
			if *full || p.MySQL() {
				checkWinDep("mysql.zip")
			}
			if *full || p.Adapt == nil || p.Redis {
				checkWinDep("dotnet.zip")
				checkWinDep("win-x64-based-readytorun.zip")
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
