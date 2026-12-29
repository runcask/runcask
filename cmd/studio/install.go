package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
func repairPlan(checks []check, nativeJDK bool) []string {
	var list []string
	for _, c := range checks {
		if c.OK {
			continue
		}
		item := map[string]string{"JDBC postgresql": "postgresql", "PostgreSQL 17": "postgresql", "pg17-windows.txz": "postgresql", "JDBC sqlite": "sqlite", "JDBC h2": "h2", "node": "node", "npm": "node", "pnpm": "pnpm", "yarn": "yarn", "mvn": "maven", "gradle": "gradle", "gradle9": "gradle9", "jre.zip": "jre.zip", "mysql.zip": "mysql.zip", "dotnet.zip": "dotnet.zip", "win-x64-based-readytorun.zip": "win-x64-based-readytorun.zip", "jre25.zip": "jre25.zip", "Java 17": "openjdk@17", "JDK 17": "openjdk@17", "mysql": "mysql@8.4", "mysqld": "mysql@8.4", "Redis": "redis", "jre8.zip": "jre8.zip", "jre21.zip": "jre21.zip"}[c.Label]
		switch c.Label {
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
		if item != "" && !slices.Contains(list, item) {
			list = append(list, item)
		}
	}
	return list
}
func prepareCommand(ctx context.Context, base, brew, item string) (*exec.Cmd, error) {
	switch item {
	case "jre.zip", "mysql.zip", "dotnet.zip", "win-x64-based-readytorun.zip":
		script := filepath.Join(base, "tools/windows-deps.sh")
		if !regular(script) {
			return nil, fmt.Errorf("未找到 %s 下载脚本，请从源码目录运行 bash tools/windows-deps.sh %s 或补齐 Windows-C2C/deps/%s", item, item, item)
		}
		return exec.CommandContext(ctx, "/bin/bash", script, item), nil
	case "jdk8", "jdk21", "jdk25", "jre25.zip", "jre8.zip", "jre21.zip":
		return exec.CommandContext(ctx, "/bin/bash", filepath.Join(base, "tools/java-runtimes.sh"), item), nil
	case "gradle", "gradle9", "h2", "sqlite", "postgresql":
		return exec.CommandContext(ctx, "/bin/bash", filepath.Join(base, "tools/portable.sh"), item), nil
	case "openjdk@8", "openjdk@17", "openjdk@21", "openjdk@25", "maven", "node", "pnpm", "yarn", "mysql@8.4", "redis":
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
	if runtime.GOOS != "darwin" {
		return errors.New("仅支持 Mac 工作台")
	}
	s.Lock()
	s.discover()
	s.v.Checks = s.checks()
	plan := slices.Clone(s.v.Install)
	s.Unlock()
	if len(plan) == 0 || approved != strings.Join(plan, ",") {
		return errors.New("环境已变化，请重新核对待安装列表")
	}
	defer func() { s.Lock(); defer s.Unlock(); s.discover(); s.v.Checks = s.checks() }()
	for i, item := range plan {
		if e := ctx.Err(); e != nil {
			return e
		}
		s.progress(i+1, "正在准备 "+item)
		sub, cancel := context.WithTimeout(ctx, 20*time.Minute)
		cmd, e := prepareCommand(sub, s.base, brewPath(), item)
		if e != nil {
			cancel()
			return e
		}
		cmd.Dir = s.base
		cmd.WaitDelay = 3 * time.Second
		err := cmd.Run()
		cancel()
		if err != nil {
			return fmt.Errorf("安装 %s 未完成，请检查联网、安装权限及已有版本，再重新检查环境", item)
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
	s.note("已完成安装并重新检查环境，请核对剩余的离线组件")
	return nil
}
