package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

type comObject struct{ methods *[21]uintptr }

//go:uintptrescapes
func (c *comObject) call(slot int, args ...uintptr) error {
	hr, _, _ := syscall.SyscallN(c.methods[slot], append([]uintptr{uintptr(unsafe.Pointer(c))}, args...)...)
	if int32(hr) < 0 {
		return errors.New("Windows 快捷方式操作失败")
	}
	return nil
}
func (c *comObject) path(slot int, value string, flags ...uintptr) error {
	p := wide(value)
	if p == nil {
		return errors.New("快捷方式路径无效")
	}
	e := c.call(slot, append([]uintptr{uintptr(unsafe.Pointer(p))}, flags...)...)
	runtime.KeepAlive(p)
	return e
}

// Limit changes to a regular .lnk on the current user's desktop with the same target.
func shortcut(target, name string, remove bool) error {
	if name != filepath.Base(name) || !strings.HasSuffix(name, ".lnk") || strings.ContainsAny(name, ":/\\") {
		return os.ErrInvalid
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ole := syscall.NewLazyDLL("ole32.dll")
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2)
	if int32(hr) < 0 {
		return os.ErrInvalid
	}
	defer ole.NewProc("CoUninitialize").Call()
	var desktop [260]uint16
	hr, _, _ = syscall.NewLazyDLL("shell32.dll").NewProc("SHGetFolderPathW").Call(0, 0x10, 0, 0, uintptr(unsafe.Pointer(&desktop[0])))
	dir := syscall.UTF16ToString(desktop[:])
	if hr != 0 || !filepath.IsAbs(dir) {
		return os.ErrNotExist
	}
	path := filepath.Join(dir, name)
	st, e := os.Lstat(path)
	exists := e == nil
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	if exists && !st.Mode().IsRegular() {
		return os.ErrExist
	}
	if !exists && remove {
		return nil
	}
	cls := syscall.GUID{Data1: 0x21401, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iid := cls
	iid.Data1 = 0x214f9
	persist := cls
	persist.Data1 = 0x10b
	var link, file *comObject
	hr, _, _ = ole.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&cls)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&link)))
	if int32(hr) < 0 || link == nil {
		return os.ErrInvalid
	}
	defer link.call(2)
	if e = link.call(0, uintptr(unsafe.Pointer(&persist)), uintptr(unsafe.Pointer(&file))); e != nil || file == nil {
		return os.ErrInvalid
	}
	defer file.call(2)
	if exists {
		if e = file.path(5, path, 0); e != nil {
			return e
		}
		var found [32768]uint16
		if e = link.call(3, uintptr(unsafe.Pointer(&found[0])), uintptr(len(found)), 0, 4); e != nil || !strings.EqualFold(syscall.UTF16ToString(found[:]), target) {
			return os.ErrExist
		}
		if remove {
			return os.Remove(path)
		}
		return nil
	}
	if e = link.path(20, target); e != nil {
		return e
	}
	if e = link.path(9, filepath.Dir(target)); e != nil {
		return e
	}
	if e = link.path(17, filepath.Join(filepath.Dir(target), "product.ico"), 0); e != nil {
		return e
	}
	return file.path(6, path, 1)
}
