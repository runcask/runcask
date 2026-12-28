package disk

import (
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

var freeDisk = syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")

func FreeBytes(dir string) (int64, bool) {
	dir, e := filepath.Abs(dir)
	if e != nil {
		return 0, false
	}
	for {
		if _, err := os.Stat(dir); err == nil {
			break
		} else if !os.IsNotExist(err) || filepath.Dir(dir) == dir {
			return 0, false
		}
		dir = filepath.Dir(dir)
	}
	name, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return 0, false
	}
	var available uint64
	ok, _, _ := freeDisk.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&available)), 0, 0)
	if ok == 0 || available > 1<<63-1 {
		return 0, false
	}
	return int64(available), true
}
