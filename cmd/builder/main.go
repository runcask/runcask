package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runcask/internal/build"
	"runcask/internal/detect"
)

func main() { os.Exit(run(os.Args[1:])) }
func usage() {
	fmt.Fprintln(os.Stderr, "Runcask v"+detect.ToolVersion+"\n  runcask deps [-deps Windows-C2C/deps] [-backup-corrupt] [all|jre.zip|...|gradle|gradle9|h2|sqlite|postgresql|win-mysql-preview|win-cache-preview]\n  runcask doctor [-deps Windows-C2C/deps] [-full] [-json] [项目根目录]\n  runcask scan [-json] 项目根目录\n  runcask build -out 新目录 [-offline] [-official] 项目根目录\n  runcask verify 构建目录\n  runcask report 构建目录\n仅对可信源码调用 build，它将执行项目脚本。")
}
func run(args []string) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		usage()
		return 0
	}
	if args[0] == "version" {
		fmt.Println(detect.ToolVersion)
		return 0
	}
	if args[0] == "deps" {
		return runDeps(args[1:])
	}
	if args[0] == "doctor" {
		return runDoctor(args[1:])
	}
	if args[0] == "report" && len(args) == 2 {
		if err := build.HTML(os.Stdout, args[1]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	if args[0] == "verify" && len(args) == 2 {
		if e := build.Verify(args[1]); e != nil {
			fmt.Fprintln(os.Stderr, e)
			return 1
		}
		fmt.Println("文件清单和 SHA-256 一致")
		return 0
	}
	if args[0] != "scan" && args[0] != "build" {
		usage()
		return 2
	}
	opts := flag.NewFlagSet(args[0], flag.ContinueOnError)
	var options build.Options
	opts.StringVar(&options.Choices.JVM, "java", "", "8、17、21、25，默认自动识别")
	opts.StringVar(&options.Choices.Framework, "framework", "", "spring、quarkus、micronaut、http、fastapi、flask、django、python、express、nestjs、nextjs、fastify 或 node")
	opts.StringVar(&options.Choices.Backend, "backend", "", "后端目录")
	opts.StringVar(&options.Choices.Module, "module", "", "启动模块")
	opts.StringVar(&options.Choices.Frontend, "frontend", "", "前端目录或 none")
	opts.StringVar(&options.Choices.Jar, "jar", "", "可执行 JAR")
	opts.StringVar(&options.Choices.DB, "db", "", "mysql、postgresql、sqlite、h2 或 none")
	opts.StringVar(&options.Choices.Database, "database", "", "数据库名")
	opts.StringVar(&options.Choices.SQL, "sql", "", "按行分隔 SQL 文件")
	opts.StringVar(&options.Choices.Cache, "cache", "", "on 或 off")
	opts.StringVar(&options.Choices.API, "api", "", "接口前缀")
	opts.StringVar(&options.Choices.UILabels, "ui-labels", "", "按行填写已核对的界面文案，不要提供凭据")
	opts.StringVar(&options.Choices.Heap, "heap", "", "Java 堆上限 MB")
	opts.StringVar(&options.Choices.Health, "health", "", "健康检查路径，要求 2xx")
	opts.StringVar(&options.Choices.Routes, "routes", "", "保留前缀的附加代理路径，逗号分隔")
	opts.StringVar(&options.Choices.WebDir, "web-dir", "", "前端产物相对路径")
	opts.StringVar(&options.Choices.DDL, "ddl", "", "on 允许 MySQL 应用管理本库表结构")
	opts.StringVar(&options.Choices.Entry, "entry", "", "首页路径")
	opts.StringVar(&options.Choices.Prefix, "prefix", "", "strip 或 keep")
	var dest string
	if args[0] == "build" {
		opts.StringVar(&options.Previous, "reuse", "", "上一份可信构建目录，按内容增量复用")
		opts.StringVar(&dest, "out", "", "新的输出目录")
		opts.BoolVar(&options.Central, "central", false, "只从 Maven Central 获取公开依赖")
		opts.BoolVar(&options.Offline, "offline", false, "使用已有 npm 与 Maven 缓存")
		opts.BoolVar(&options.Official, "official", false, "将 npm 镜像替换为官方源")
	}
	machine := opts.Bool("json", false, "JSON 输出")
	if opts.Parse(args[1:]) != nil || opts.NArg() != 1 {
		usage()
		return 2
	}
	root := opts.Arg(0)
	p := detect.Inspect(root, options.Choices)
	if args[0] == "build" {
		if !p.Ready() {
			if *machine {
				_ = json.NewEncoder(os.Stdout).Encode(p)
			} else {
				summary(p)
			}
			return 1
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
		defer cancel()
		report, e := build.Run(ctx, root, dest, options)
		if e != nil {
			if *machine {
				_ = json.NewEncoder(os.Stdout).Encode(func() any {
					var d *build.Diagnosis
					errors.As(e, &d)
					return map[string]any{"error": e.Error(), "diagnosis": d}
				}())
			} else {
				fmt.Fprintln(os.Stderr, e)
			}
			return 1
		}
		if *machine {
			if json.NewEncoder(os.Stdout).Encode(report) != nil {
				return 1
			}
		} else {
			for _, note := range report.Project.Findings {
				if note.Level == "warning" {
					fmt.Fprintf(os.Stderr, "[%s] %s\n", note.Code, note.Message)
				}
			}
			fmt.Printf("构建通过，已校验 %d 个文件。仅供内部使用。\n%s\n", len(report.Files), dest)
		}
		return 0
	}
	if *machine {
		out := json.NewEncoder(os.Stdout)
		out.SetIndent("", "  ")
		if out.Encode(p) != nil {
			return 1
		}
	} else {
		summary(p)
	}
	if !p.Ready() {
		return 1
	}
	return 0
}
func summary(p detect.Project) {
	fmt.Printf("Runcask %s  ·  %s\n", detect.ToolVersion, p.Name)
	if a := p.Adapt; a != nil {
		if p.IsPython() {
			fmt.Printf("运行库 Python 3 · 框架 %s · 入口 %s\n", p.Engine(), a.StartFile)
		} else if p.IsNode() {
			fmt.Printf("运行库 Node.js · 框架 %s · 入口 %s\n", p.Engine(), a.StartFile)
		} else {
			fmt.Printf("运行库 Java %d · 框架 %s\n", p.JVM(), p.Engine())
		}
		fmt.Printf("构建 %s · 目录 %s · 模块 %s · JAR %s\n前端 %s %s · 入口 %s · 接口 %s\n数据库 %s · 缓存 %t · SQL %v\n", a.Tool, a.Backend, a.Module, a.Jar, a.Frontend, a.WebScript, a.Entry, p.API, p.Database, p.Redis, p.Scripts)
		for _, f := range p.Findings {
			fmt.Printf("[%s] %s %s %s\n", f.Level, f.Code, f.File, f.Message)
		}
		return
	}
	fmt.Printf("前端    Vue %s  ·  Vite %s  ·  %s  ·  %s\n", p.Vue, p.Vite, p.Router, p.API)
	fmt.Printf("后端    Java %s  ·  Spring Boot %s  ·  若依 %s  ·  %s（%d 个模块）\n", p.Java, p.SpringBoot, p.RuoYi, p.Module, len(p.Modules))
	fmt.Printf("数据    MySQL %s  ·  SQL 文件 %d 个（含入口） ·  Redis 配置 %t\n", p.Database, len(p.Scripts), p.Redis)
	for _, f := range p.Findings {
		fmt.Printf("[%s] %s  %s  %s\n", f.Level, f.Code, f.File, f.Message)
	}
	if p.Ready() {
		fmt.Printf("扫描通过。拟执行 npm ci → npm run build:prod → mvn -B -ntp -pl %s -am package\n", p.Module)
	} else {
		fmt.Println("检查未通过，请先解决 error")
	}
}
