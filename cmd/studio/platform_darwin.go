//go:build darwin

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func builderDataRoot() string {
	root := filepath.Join(os.Getenv("HOME"), "Library", "Application Support", "Runcask")
	if _, err := os.Stat(filepath.Join(root, "studio")); os.IsNotExist(err) {
		legacyRoot := filepath.Join(os.Getenv("HOME"), "Library", "Application Support", "Project2App")
		if _, err := os.Stat(filepath.Join(legacyRoot, "C2C", "studio")); err == nil {
			root = filepath.Join(legacyRoot, "C2C")
		} else if _, err := os.Stat(filepath.Join(legacyRoot, "studio")); err == nil {
			root = legacyRoot
		}
	}
	return root
}

func chooseFolder(ctx context.Context) (string, error) {
	out, e := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", `POSIX path of (choose folder with prompt "选择 Java、Python、Node.js 项目根目录或存放 JAR、WAR 的文件夹")`).Output()
	if e != nil {
		return "", e
	}
	return filepath.Clean(strings.TrimSpace(string(out))), nil
}

func revealPath(path string) error {
	cmd := exec.Command("/usr/bin/open", "-R", path)
	if e := cmd.Start(); e != nil {
		return e
	}
	go cmd.Wait()
	return nil
}

const (
	trashMoveIsReversible = true
	trashLabel            = "废纸篓"
)

func trashStagedFolder(ctx context.Context, base, dir string) (string, error) {
	helper := filepath.Join(base, "Runcask.app", "Contents", "MacOS", "Runcask")
	tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(tctx, helper, "--trash-staged-exports", dir)
	out, e := cmd.Output()
	if e != nil || !filepath.IsAbs(string(out)) {
		return dir, errors.New("系统未能移动到废纸篓，请检查磁盘及权限。若文件未复原，请检查废纸篓或输出目录中的 Runcask 文件夹")
	}
	return string(out), nil
}
