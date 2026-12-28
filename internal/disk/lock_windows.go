package disk

import (
	"errors"
	"syscall"
)

var ErrLocked = errors.New("资源正被占用")

// Lock acquires a non-blocking exclusive OS file lock that Windows releases on process exit.
func Lock(path string) (func(), error) {
	p, e := syscall.UTF16PtrFromString(path)
	if e != nil {
		return nil, e
	}
	h, e := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if e != nil {
		if errors.Is(e, syscall.Errno(32)) || errors.Is(e, syscall.Errno(33)) {
			return nil, ErrLocked
		}
		return nil, e
	}
	return func() { syscall.CloseHandle(h) }, nil
}
