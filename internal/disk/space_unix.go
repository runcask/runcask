//go:build darwin || linux

package disk

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

func FreeBytes(dir string) (int64, bool) {
	for {
		var stat syscall.Statfs_t
		err := syscall.Statfs(dir, &stat)
		if err == nil {
			return int64(stat.Bavail) * int64(stat.Bsize), true
		}
		if !errors.Is(err, os.ErrNotExist) || filepath.Dir(dir) == dir {
			return 0, false
		}
		dir = filepath.Dir(dir)
	}
}
