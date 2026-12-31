//go:build !darwin && !windows

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

func builderDataRoot() string {
	if cfg, err := os.UserConfigDir(); err == nil && cfg != "" {
		return filepath.Join(cfg, "runcask")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".runcask")
}

func chooseFolder(_ context.Context) (string, error) {
	return "", errors.New("当前系统请直接粘贴文件夹绝对路径")
}

func revealPath(_ string) error {
	return errors.New("当前系统暂不支持定位文件")
}

const (
	trashMoveIsReversible = false
	trashLabel            = "废纸篓"
)

func trashStagedFolder(_ context.Context, _, dir string) (string, error) {
	return dir, errors.New("当前系统暂不支持移入废纸篓")
}
