//go:build !windows

package disk

import (
	"errors"
	"os"
)

// CheckPrivateDir verifies that path is an existing directory (not a symlink)
// accessible only to the current user (no group/other permission bits).
func CheckPrivateDir(path string) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return errors.New("目录权限不安全，仅允许当前用户访问")
	}
	return nil
}

// CheckPrivateFile verifies that path is an existing regular file (not a symlink)
// accessible only to the current user (no group/other permission bits).
func CheckPrivateFile(path string) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 {
		return errors.New("文件权限不安全，仅允许当前用户访问")
	}
	return nil
}

// EnsurePrivateDir creates path with owner-only permissions if absent, then verifies it.
// If path already exists with overly permissive permissions, it returns an error rather
// than silently masking a weakened directory.
func EnsurePrivateDir(path string) error {
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		if err := os.MkdirAll(path, 0700); err != nil {
			return err
		}
	}
	return CheckPrivateDir(path)
}

// LockdownPrivateFile applies owner-only permissions to a newly created private file
// and verifies the resulting permissions.
func LockdownPrivateFile(path string) error {
	if err := os.Chmod(path, 0600); err != nil {
		return err
	}
	return CheckPrivateFile(path)
}
