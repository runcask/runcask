package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runcask/internal/runtimefetch"
	"runtime"
	"slices"
	"strings"
	"time"
)

func brewPath() string {
	for _, path := range []string{"/opt/homebrew/bin/brew", "/usr/local/bin/brew"} {
		if executable(path) {
			return path
		}
	}
	return ""
}
func repairItemFor(label string, nativeJDK bool) string {
	return repairItemForOS(label, nativeJDK, runtime.GOOS)
}
func repairItemForOS(label string, nativeJDK bool, goos string) string {
	if goos == "windows" {
		switch label {
		case "JDBC postgresql", "PostgreSQL 17", "pg17-windows.txz":
			return "postgresql"
		case "JDBC sqlite":
			return "sqlite"
		case "JDBC h2":
			return "h2"
		case "gradle":
			return "gradle"
		case "gradle9":
			return "gradle9"
		case "jre.zip", "mysql.zip", "dotnet.zip", "win-x64-based-readytorun.zip", "jre8.zip", "jre21.zip", "jre25.zip":
			return label
		case "mysql", "mysqld":
			return "win-mysql-preview"
		case "Garnet 缓存", "Redis":
			return "win-cache-preview"
		}
		return ""
	}
	item := map[string]string{"JDBC postgresql": "postgresql", "PostgreSQL 17": "postgresql", "pg17-windows.txz": "postgresql", "JDBC sqlite": "sqlite", "JDBC h2": "h2", "node": "node", "Node.js": "node", "npm": "node", "Python 3": "python", "pnpm": "pnpm", "yarn": "yarn", "mvn": "maven", "gradle": "gradle", "gradle9": "gradle9", "jre.zip": "jre.zip", "mysql.zip": "mysql.zip", "dotnet.zip": "dotnet.zip", "win-x64-based-readytorun.zip": "win-x64-based-readytorun.zip", "jre25.zip": "jre25.zip", "Java 17": "openjdk@17", "JDK 17": "openjdk@17", "mysql": "mysql@8.4", "mysqld": "mysql@8.4", "Redis": "redis", "jre8.zip": "jre8.zip", "jre21.zip": "jre21.zip"}[label]
	switch label {
	case "JDK 8", "Java 8":
		if nativeJDK {
			item = "jdk8"
		} else {
			item = "openjdk@8"
		}
	case "Java 25", "JDK 25":
		if nativeJDK {
			item = "jdk25"
		} else {
			item = "openjdk@25"
		}
	case "Java 21", "JDK 21":
		if nativeJDK {
			item = "jdk21"
		} else {
			item = "openjdk@21"
		}
	}
	return item
}
func repairPlan(checks []check, nativeJDK bool) []string {
	var list []string
	for _, c := range checks {
		if c.OK {
			continue
		}
		if item := repairItemFor(c.Label, nativeJDK); item != "" && !slices.Contains(list, item) {
			list = append(list, item)
		}
	}
	return list
}
func corruptRepairPlan(checks []check, nativeJDK bool) []string {
	var list []string
	for _, c := range checks {
		if c.OK || !c.Corrupt {
			continue
		}
		if item := repairItemFor(c.Label, nativeJDK); item != "" && !slices.Contains(list, item) {
			list = append(list, item)
		}
	}
	return list
}
func windowsDepsScript(base string) string {
	for _, rel := range []string{"tools/windows-deps.sh", "Runcask.app/Contents/Resources/windows-deps.sh"} {
		candidate := filepath.Join(base, filepath.FromSlash(rel))
		if regular(candidate) {
			return candidate
		}
	}
	return ""
}
func prepareCommand(ctx context.Context, base, brew, item string) (*exec.Cmd, error) {
	return prepareCommandWithOptions(ctx, base, brew, item, false)
}
func prepareCommandWithOptions(ctx context.Context, base, brew, item string, backupCorrupt bool) (*exec.Cmd, error) {
	switch item {
	case "jre.zip", "mysql.zip", "dotnet.zip", "win-x64-based-readytorun.zip":
		script := windowsDepsScript(base)
		if script == "" {
			return nil, fmt.Errorf("未找到 %s 下载脚本，请从源码目录运行 bash tools/windows-deps.sh %s 或补齐 Windows-C2C/deps/%s", item, item, item)
		}
		args := []string{script}
		if backupCorrupt {
			args = append(args, "--backup-corrupt")
		}
		args = append(args, item)
		cmd := exec.CommandContext(ctx, "/bin/bash", args...)
		env := os.Environ()
		if os.Getenv("P2A_DEPS") == "" {
			env = append(env, "P2A_DEPS="+filepath.Join(base, "Windows-C2C", "deps"))
		}
		cmd.Env = env
		return cmd, nil
	case "jdk8", "jdk21", "jdk25", "jre25.zip", "jre8.zip", "jre21.zip":
		cmd := exec.CommandContext(ctx, "/bin/bash", filepath.Join(base, "tools/java-runtimes.sh"), item)
		if backupCorrupt {
			cmd.Env = append(os.Environ(), "P2A_BACKUP_CORRUPT=1")
		}
		return cmd, nil
	case "gradle", "gradle9", "h2", "sqlite", "postgresql":
		cmd := exec.CommandContext(ctx, "/bin/bash", filepath.Join(base, "tools/portable.sh"), item)
		if backupCorrupt {
			cmd.Env = append(os.Environ(), "P2A_BACKUP_CORRUPT=1")
		}
		return cmd, nil
	case "openjdk@8", "openjdk@17", "openjdk@21", "openjdk@25", "maven", "node", "python", "pnpm", "yarn", "mysql@8.4", "redis":
		if brew == "" {
			return nil, errors.New("未找到 Homebrew，请安装 Homebrew 或手动提供所列工具，然后重新检查")
		}
		cmd := exec.CommandContext(ctx, brew, "install", "--formula", item)
		cmd.Env = append(os.Environ(), "HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_INSTALL_CLEANUP=1", "HOMEBREW_NO_INSTALLED_DEPENDENTS_CHECK=1", "HOMEBREW_NO_INSTALL_UPGRADE=1", "NONINTERACTIVE=1")
		return cmd, nil
	}
	return nil, errors.New("不支持此组件")
}
func (s *studio) install(ctx context.Context, approved string) error {
	return s.installWithOptions(ctx, approved, false)
}
func (s *studio) installWithOptions(ctx context.Context, approved string, backupCorrupt bool) error {
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		return errors.New("当前系统暂不支持自动配置工具，请按路径手动准备")
	}
	s.Lock()
	s.discover()
	s.v.Checks = s.checks()
	plan := slices.Clone(s.v.Install)
	corrupt := slices.Clone(s.v.CorruptInstall)
	s.Unlock()
	if len(plan) == 0 || approved != strings.Join(plan, ",") {
		return errors.New("环境已变化，请重新核对待安装列表")
	}
	if len(corrupt) > 0 && !backupCorrupt {
		return fmt.Errorf("检测到校验异常的组件（%s），请先确认「备份异常文件并重新下载」后再继续", strings.Join(corrupt, "、"))
	}
	defer func() { s.Lock(); defer s.Unlock(); s.discover(); s.v.Checks = s.checks() }()
	repairedCorrupt := false
	for i, item := range plan {
		if e := ctx.Err(); e != nil {
			return e
		}
		itemCorrupt := backupCorrupt && slices.Contains(corrupt, item)
		if itemCorrupt {
			s.progress(i+1, "正在备份异常文件并重新准备 "+item)
		} else {
			s.progress(i+1, "正在准备 "+item)
		}
		sub, cancel := context.WithTimeout(ctx, 20*time.Minute)
		var err error
		if runtime.GOOS == "windows" || (runtime.GOOS == "darwin" && slices.Contains([]string{"postgresql", "gradle", "gradle9"}, item)) {
			err = runtimefetch.Prepare(sub, s.base, item, runtimefetch.Options{
				BackupCorrupt: itemCorrupt,
				Log:           func(msg string) { s.note(msg) },
			})
		} else {
			cmd, e := prepareCommandWithOptions(sub, s.base, brewPath(), item, itemCorrupt)
			if e != nil && runtimefetch.SupportedItem(item) {
				// Pure-Go fallback on macOS if a shell downloader script is absent.
				err = runtimefetch.Prepare(sub, s.base, item, runtimefetch.Options{
					BackupCorrupt: itemCorrupt,
					Log:           func(msg string) { s.note(msg) },
				})
			} else if e != nil {
				cancel()
				return e
			} else {
				cmd.Dir = s.base
				cmd.WaitDelay = 3 * time.Second
				err = cmd.Run()
			}
		}
		cancel()
		if err != nil {
			return fmt.Errorf("安装 %s 未完成（%v），请检查联网、安装权限及已有版本，再重新检查环境", item, err)
		}
		if itemCorrupt {
			repairedCorrupt = true
		}
	}
	s.Lock()
	s.discover()
	s.v.Checks = s.checks()
	left := len(s.v.Install)
	s.Unlock()
	if left > 0 {
		return errors.New("仍有工具未就绪，请检查路径及版本覆盖设置")
	}
	if repairedCorrupt {
		s.note("已备份异常文件并重新下载校验，环境已重新检查")
	} else {
		s.note("已完成安装并重新检查环境，请核对剩余的离线组件")
	}
	return nil
}
