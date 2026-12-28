package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"project2app/internal/probe"
	"runtime"
	"strings"
	"time"
)

func main() {
	if runtime.GOOS == "windows" && len(os.Args) == 1 {
		exe, err := os.Executable()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		root := filepath.Dir(exe)
		in := bufio.NewReader(os.Stdin)
		fmt.Println("C2C / Windows x64 · 临时验证环境，数据会在退出时清空。只运行你信任的测试包。")
		fmt.Println("输入 1 进行检查，输入 2 检查并开放本机预览 10 分钟，其他输入退出。")
		mode, _ := in.ReadString('\n')
		mode = strings.TrimSpace(mode)
		if mode != "1" && mode != "2" {
			return
		}
		os.Args = append(os.Args, "-kit", filepath.Join(root, "deps"), "-bundle", filepath.Join(root, "app"))
		if mode == "2" {
			os.Args = append(os.Args, "-preview", "10m")
		}
		code := run()
		fmt.Println("按回车关闭")
		in.ReadString('\n')
		os.Exit(code)
	}
	os.Exit(run())
}
func run() int {
	kit := flag.String("kit", "", "Windows 离线组件压缩包目录")
	var cfg probe.Config
	flag.StringVar(&cfg.Bundle, "bundle", "", "可信的 V0.1 C2C 构建目录")
	flag.StringVar(&cfg.JavaHome, "java", "", "Java 17 的根目录")
	flag.StringVar(&cfg.MySQLHome, "mysql", "", "MySQL 8.4 解压目录")
	flag.StringVar(&cfg.Cache, "cache", "", "GarnetServer 或 redis-server 可执行文件")
	flag.StringVar(&cfg.Dotnet, "dotnet", "", ".NET 运行时目录（Garnet 需要）")
	flag.BoolVar(&cfg.Garnet, "garnet", false, "使用 Garnet 配置与 Lua")
	preview := flag.Duration("preview", 0, "可选的本机预览时长，例如 10m；数据退出后清空")
	flag.Parse()
	if *preview < 0 || *preview > time.Hour || flag.NArg() != 0 {
		flag.Usage()
		return 2
	}
	if *kit != "" {
		if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
			fmt.Fprintln(os.Stderr, "仅限 Windows x64")
			return 2
		}
		dir, err := os.MkdirTemp("", "p2akit-")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer os.RemoveAll(dir)
		fmt.Fprintln(os.Stderr, "正在校验并展开四个运行库…")
		if err := probe.Unpack(*kit, dir, &cfg); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	r, e := probe.Check(ctx, cfg, *preview)
	stop()
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if enc.Encode(r) != nil {
		return 1
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		return 1
	}
	return 0
}
