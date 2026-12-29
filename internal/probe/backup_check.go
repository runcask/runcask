package probe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runcask/internal/build"
	"runcask/internal/disk"
	"slices"
	"strings"
	"time"
)

// BackupCheck contains no local paths, credentials, file names or SQL.
type BackupCheck struct {
	RestoreBytes, Free  int64
	Known               bool
	ID, Engine, Checked string
	Files, Bytes        int64
}

func realDir(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.IsDir()
}
func regularFile(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.Mode().IsRegular()
}

func snapshot(root, id string) (string, string, error) {
	b := filepath.Join(root, "backups")
	dir := filepath.Join(b, id)
	path := filepath.Join(dir, "snapshot")
	hash := filepath.Join(dir, "sha256")
	if !realDir(b) || !slices.Contains(backups(root), id) || !realDir(dir) || !realDir(path) || !regularFile(hash) {
		return "", "", errors.New("找不到完整的本机备份，请检查备份目录")
	}
	meta, err := os.Lstat(hash)
	if err != nil || meta.Size() != 64 {
		return "", "", errors.New("备份摘要格式错误")
	}
	digest, err := os.ReadFile(hash)
	if err != nil {
		return "", "", err
	}
	return path, string(digest), nil
}

func checkState(ctx context.Context, root, dir, bundle string) (string, error) {
	next, err := readState(dir)
	if err != nil {
		return "", err
	}
	var currentSchema string
	cur := filepath.Join(root, "current")
	if _, err := os.Lstat(cur); err == nil {
		old, e := readState(cur)
		if e != nil {
			return "", e
		}
		currentSchema = old.Schema
		if !sameSchema(old.Schema, next.Schema) && bundle == "" {
			return "", errors.New("备份结构不兼容，已保留当前数据")
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if bundle != "" {
		if err := build.VerifyContext(ctx, bundle); err != nil {
			return "", err
		}
		seed, err := seedText(bundle)
		if err != nil {
			return "", err
		}
		if currentSchema != "" && !sameSchema(currentSchema, schemaHash(seed)) {
			if _, e := increments(bundle, currentSchema); e != nil {
				return "", incompatible
			}
		}
		if !sameSchema(schemaHash(seed), next.Schema) {
			if _, err := increments(bundle, next.Schema); err != nil {
				return "", errors.New("备份与当前应用的数据库或初始化脚本不兼容，请先切换到匹配的构建版本")
			}
		}
	}
	engine := "MySQL"
	switch {
	case strings.HasPrefix(next.Schema, "postgresql-"):
		engine = "PostgreSQL"
	case strings.HasPrefix(next.Schema, "sqlite-"):
		engine = "SQLite"
	case strings.HasPrefix(next.Schema, "h2-"):
		engine = "H2"
	case isNoDBSchema(next.Schema):
		engine = "无数据库"
	}
	return engine, ctx.Err()
}

// VerifyBackup checks the on-disk snapshot, never creating a restore directory.
func VerifyBackup(ctx context.Context, root, id, bundle string) (BackupCheck, error) {
	var result BackupCheck
	if bundle == "" {
		return result, errors.New("请先选择可用的应用版本")
	}
	unlock, err := locked(root)
	if err != nil {
		return result, err
	}
	defer unlock()
	dir, expected, err := snapshot(root, id)
	if err != nil {
		return result, err
	}
	actual, err := fingerprintContext(ctx, dir, &result)
	if err != nil {
		return result, err
	}
	if actual != expected {
		return result, errors.New("备份摘要不符，文件可能损坏或被改动")
	}
	result.Engine, err = checkState(ctx, root, dir, bundle)
	if err != nil {
		return BackupCheck{}, err
	}
	result.RestoreBytes, err = restoreBytes(ctx, root, result.Bytes)
	if err != nil {
		return BackupCheck{}, err
	}
	result.Free, result.Known = disk.FreeBytes(root)
	result.ID = id
	result.Checked = time.Now().Format("2006-01-02 15:04:05")
	return result, nil
}

func RestoreBackup(root, id, bundle string) (string, error) {
	if bundle == "" {
		return "", errors.New("请先选择可用的应用版本")
	}
	return manage(root, "restore", id, bundle)
}
