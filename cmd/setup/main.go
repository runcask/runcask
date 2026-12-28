package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"project2app/internal/release"
	"runtime"
)

const (
	yes        = 6
	no         = 7
	confirm    = 4
	cancelable = 3
	info       = 64
	warn       = 48
	failure    = 16
	defaultNo  = 256
)

func linkName(p release.Product) string {
	if p.ID == "C2C" && p.Title == release.DefaultProduct().Title {
		return "C2C Project2App.lnk"
	}
	return p.Title + " (" + p.ID + ").lnk"
}
func main() {
	if runtime.GOOS != "windows" {
		fmt.Println("请在 Windows x64 上运行安装包")
		return
	}
	if e := run(); e != nil {
		dialog("Project2App · 操作未完成", e.Error(), failure)
	}
}
func run() error {
	src, e := os.Executable()
	if e != nil {
		return e
	}
	p, e := release.PackageProduct(src)
	if e != nil {
		return e
	}
	dir := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("未找到当前用户的应用目录")
	}
	root := filepath.Join(dir, "Project2App", p.ID)
	program := filepath.Join(root, "program")
	path := filepath.Join(program, "Project2App.exe")
	caption := p.Title + "   " + p.Version
	if p.Brand.Publisher != "" {
		caption += "  ·  " + p.Brand.Publisher
	}
	_, err := os.Stat(program)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	installed := err == nil
	previous := p
	if installed {
		previous, e = release.InstalledProduct(program)
		if e != nil {
			return e
		}
		if previous.ID != p.ID {
			return fmt.Errorf("已有程序的项目标识与安装包不一致，已停止")
		}
	}
	message := "仅供内部试用。安装到当前用户目录\n" + root + "\n\n包含应用及所需的离线运行库。请保留足够的磁盘空间。\n\n现在安装并创建桌面快捷方式吗？"
	kind := confirm
	if installed {
		message = "已安装 " + previous.Title + "  " + previous.Version + "\n" + root + "\n\n请先停止应用并退出工作台。\n\n选「是」更新程序并备份已有数据。\n选「否」进入卸载确认，保留数据。\n选「取消」退出。"
		kind = cancelable
	}
	if p.Brand.Welcome != "" {
		message = p.Brand.Welcome + "\n\n" + message
	}
	choice := welcome(src, p, caption, message, kind)
	if installed && choice == no {
		if dialog(caption, "确定卸载 "+previous.Title+" 吗？\n\n数据库、上传文件和备份仍保留在\n"+root, confirm|warn|defaultNo) != yes {
			return nil
		}
		if e = working(previous.Title, "正在核对并移除程序文件…", previous.Brand.Accent, func() error { return release.Uninstall(root) }); e != nil {
			return e
		}
		msg := "已卸载，数据保留在\n" + root
		if shortcut(path, linkName(previous), true) != nil {
			msg += "\n请检查桌面快捷方式。"
		}
		dialog(caption, msg, info)
		return nil
	}
	if choice != yes {
		return nil
	}
	if e = working(p.Title, "正在解压并核对离线组件，请稍候…", p.Brand.Accent, func() error { return release.Install(src, root) }); e != nil {
		return e
	}
	msg := "安装完成。现在打开工作台吗？\n\n" + path
	if shortcut(path, linkName(p), false) != nil {
		msg += "\n\n无法创建桌面快捷方式，请从以上路径启动。"
	} else if installed && linkName(previous) != linkName(p) {
		_ = shortcut(path, linkName(previous), true)
	}
	if dialog(caption, msg, confirm|info) == yes {
		app := exec.Command(path)
		app.Dir = program
		separateWindow(app)
		return app.Start()
	}
	return nil
}
