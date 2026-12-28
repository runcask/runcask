package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"project2app/internal/release"
)

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "update-key" || os.Args[1] == "update-feed") {
		if err := publisher(os.Args[1], os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	dest := flag.String("dest", "C2C-Setup.exe", "新的 Windows x64 安装包路径")
	bundle := flag.String("bundle", release.Demo("."), "已清理配置的构建目录")
	p := release.DefaultProduct()
	flag.StringVar(&p.Title, "title", p.Title, "安装器与工作台显示名称")
	flag.StringVar(&p.Version, "version", p.Version, "应用版本号")
	flag.StringVar(&p.ID, "id", p.ID, "工作台中的固定项目标识，决定安装位置")
	flag.StringVar(&p.Brand.Publisher, "publisher", "", "发布方")
	flag.StringVar(&p.Brand.Welcome, "welcome", "", "安装欢迎语")
	flag.StringVar(&p.Brand.Splash, "splash", "", "启动画面文案")
	flag.StringVar(&p.Brand.Accent, "accent", "", "品牌色 #RRGGBB")
	icon := flag.String("icon", "", "桌面快捷方式使用的正方形 PNG")
	full := flag.Bool("full", false, "包含完整运行库")
	sign := flag.Bool("sign", false, "使用已配置的 Authenticode 证书签名并校验")
	flag.Parse()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if e := release.PublishWithSigning(ctx, "bin", *bundle, "Windows-C2C/deps", *dest, p, *icon, *full, *sign, func(n int, name string) { fmt.Printf("[%d/5] %s\n", n, name) }); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
	if *sign {
		fmt.Println("已签名并校验内外两个 EXE")
	} else {
		fmt.Println("未签名试用包")
	}
	fmt.Printf("外层压缩节省 %.2f MiB\n", float64(release.CompressionSavings(*dest))/(1<<20))
	fmt.Println("已试解压并校验", *dest)
}
