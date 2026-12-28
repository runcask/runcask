//go:build !windows

package disk

import (
	"errors"
	"os"
	"syscall"
)

var ErrLocked = errors.New("资源正被占用")

// Lock acquires a non-blocking exclusive OS file lock that the kernel releases on process exit.
func Lock(path string) (func(), error) {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return nil, ErrLocked
	}
	return func() { f.Close() }, nil
}
