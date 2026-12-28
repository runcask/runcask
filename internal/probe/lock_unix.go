//go:build !windows

package probe

import (
	"errors"
	"os"
	"syscall"
)

func acquire(path string) (func(), error) {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return nil, errors.New("该应用已在运行，请先停止")
	}
	return func() { f.Close() }, nil
}
