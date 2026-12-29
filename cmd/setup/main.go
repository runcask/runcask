package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runcask/internal/release"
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
		return "C2C Runcask.lnk"
	}
	return p.Title + " (" + p.ID + ").lnk"
}

func legacyLinkName(p release.Product) string {
	if p.ID == "C2C" && p.Title == release.DefaultProduct().Title {
		return "C2C Project2App.lnk"
	}
	return p.Title + " (" + p.ID + ").lnk"
}

func removeLegacyShortcuts(legacyProgram string, p release.Product) {
	names := []string{legacyLinkName(p)}
	if cur := linkName(p); cur != names[0] {
		names = append(names, cur)
	}
	for _, exe := range []string{release.LauncherLegacy, release.LauncherCurrent} {
		target := filepath.Join(legacyProgram, exe)
		for _, name := range names {
			_ = shortcut(target, name, true)
		}
	}
}

func main() {
	if runtime.GOOS != "windows" {
		fmt.Println("请在 Windows x64 上运行安装包")
		return
	}
	if e := run(); e != nil {
		dialog("Runcask · 操作未完成", e.Error(), failure)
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
	root := filepath.Join(dir, "Runcask", p.ID)
	legacyRoot := filepath.Join(dir, "Project2App", p.ID)
	plan, e := release.InspectRoots(root, legacyRoot, p)
	if e != nil {
		return e
	}

	program := filepath.Join(root, "program")
	caption := p.Title + "   " + p.Version
	if p.Brand.Publisher != "" {
		caption += "  ·  " + p.Brand.Publisher
	}

	installed := plan.NewInstalled || plan.LegacyInstalled
	previous := plan.Previous
	var message string
	kind := confirm
	switch {
	case plan.NeedsMigration && plan.LegacyInstalled:
		message = "检测到旧版 " + previous.Title + "  " + previous.Version + "\n" + legacyRoot + "\n\n请先停止应用并退出旧版工作台。\n\n选「是」先备份旧数据，再迁移并升级到\n" + root + "\n选「否」进入旧版卸载确认，保留数据。\n选「取消」退出。"
		kind = cancelable
	case plan.NeedsMigration:
		message = "检测到旧版数据目录\n" + legacyRoot + "\n\n安装前将先备份并校验旧数据，再迁移到\n" + root + "\n\n现在迁移并安装 " + p.Title + " 吗？"
	case plan.NewInstalled:
		message = "已安装 " + previous.Title + "  " + previous.Version + "\n" + root + "\n\n请先停止应用并退出工作台。\n\n选「是」更新程序并备份已有数据。\n选「否」进入卸载确认，保留数据。\n选「取消」退出。"
		kind = cancelable
	default:
		message = "仅供内部试用。安装到当前用户目录\n" + root + "\n\n包含应用及所需的离线运行库。请保留足够的磁盘空间。\n\n现在安装并创建桌面快捷方式吗？"
	}
	if p.Brand.Welcome != "" {
		message = p.Brand.Welcome + "\n\n" + message
	}
	choice := welcome(src, p, caption, message, kind)
	if installed && choice == no {
		targetRoot := plan.InstalledRoot
		if dialog(caption, "确定卸载 "+previous.Title+" 吗？\n\n数据库、上传文件和备份仍保留在\n"+targetRoot, confirm|warn|defaultNo) != yes {
			return nil
		}
		targetProgram := filepath.Join(targetRoot, "program")
		oldLauncher, _ := release.InstalledLauncher(targetProgram)
		if e = working(previous.Title, "正在核对并移除程序文件…", previous.Brand.Accent, func() error { return release.Uninstall(targetRoot) }); e != nil {
			return e
		}
		msg := "已卸载，数据保留在\n" + targetRoot
		if plan.LegacyInstalled {
			removeLegacyShortcuts(targetProgram, previous)
		} else if oldLauncher != "" && shortcut(oldLauncher, linkName(previous), true) != nil {
			msg += "\n请检查桌面快捷方式。"
		}
		dialog(caption, msg, info)
		return nil
	}
	if choice != yes {
		return nil
	}

	oldNewLauncher := ""
	if plan.NewInstalled {
		oldNewLauncher, _ = release.InstalledLauncher(program)
	}
	progressMsg := "正在解压并核对离线组件，请稍候…"
	if plan.NeedsMigration {
		progressMsg = "正在备份并迁移旧版数据，核对离线组件…"
	}
	if e = working(p.Title, progressMsg, p.Brand.Accent, func() error { return release.InstallWithMigration(src, root, legacyRoot) }); e != nil {
		return e
	}
	path, e := release.InstalledLauncher(program)
	if e != nil {
		return e
	}
	if plan.NeedsMigration {
		removeLegacyShortcuts(filepath.Join(legacyRoot, "program"), previous)
	} else if plan.NewInstalled && oldNewLauncher != "" && (oldNewLauncher != path || linkName(previous) != linkName(p)) {
		_ = shortcut(oldNewLauncher, linkName(previous), true)
	}
	msg := "安装完成。现在打开工作台吗？\n\n" + path
	if plan.NeedsMigration {
		msg = "旧版数据已备份并迁移完成。现在打开工作台吗？\n\n" + path
	}
	if shortcut(path, linkName(p), false) != nil {
		msg += "\n\n无法创建桌面快捷方式，请从以上路径启动。"
	}
	if dialog(caption, msg, confirm|info) == yes {
		app := exec.Command(path)
		app.Dir = program
		separateWindow(app)
		return app.Start()
	}
	return nil
}
