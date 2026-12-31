package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runcask/internal/runtimefetch"
)

func runDeps(args []string) int {
	opts := flag.NewFlagSet("deps", flag.ContinueOnError)
	depsDir := opts.String("deps", "", "Windows 离线运行库目录（默认 Windows-C2C/deps）")
	backup := opts.Bool("backup-corrupt", false, "下载并校验通过后，将已有的异常文件备份为 *.corrupt-* 再写入")
	if opts.Parse(args) != nil {
		fmt.Fprintln(os.Stderr, "用法: runcask deps [-deps Windows-C2C/deps] [-backup-corrupt] [all|jre.zip|mysql.zip|dotnet.zip|win-x64-based-readytorun.zip|jre8.zip|jre21.zip|jre25.zip|gradle|gradle9|h2|sqlite|postgresql|win-mysql-preview|win-cache-preview ...]")
		return 2
	}
	items := opts.Args()
	if len(items) == 0 {
		items = []string{"all"}
	}
	for _, item := range items {
		if !runtimefetch.SupportedItem(item) {
			fmt.Fprintf(os.Stderr, "不支持的组件：%s\n", item)
			return 2
		}
	}
	cwd, _ := os.Getwd()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	fetchOpts := runtimefetch.Options{
		DepsDir:       *depsDir,
		BackupCorrupt: *backup,
		Log:           func(msg string) { fmt.Println(msg) },
	}
	for _, item := range items {
		if err := runtimefetch.Prepare(ctx, cwd, item, fetchOpts); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	return 0
}
