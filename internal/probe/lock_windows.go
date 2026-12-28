package probe

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

func acquire(path string) (func(), error) {
	p, e := syscall.UTF16PtrFromString(path)
	if e != nil {
		return nil, e
	}
	h, e := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if e != nil {
		return nil, fmt.Errorf("无法独占应用数据目录 %w", e)
	}
	return func() { syscall.CloseHandle(h) }, nil
}

type blob struct {
	size uint32
	data *byte
}

func protect(b []byte, seal bool) ([]byte, error) {
	if len(b) == 0 {
		return nil, fmt.Errorf("empty data")
	}
	method := "CryptUnprotectData"
	if seal {
		method = "CryptProtectData"
	}
	in := blob{uint32(len(b)), &b[0]}
	var out blob
	ok, _, e := syscall.NewLazyDLL("crypt32.dll").NewProc(method).Call(uintptr(unsafe.Pointer(&in)), 0, 0, 0, 0, 1, uintptr(unsafe.Pointer(&out)))
	runtime.KeepAlive(b)
	if ok == 0 {
		return nil, e
	}
	defer syscall.LocalFree(syscall.Handle(unsafe.Pointer(out.data)))
	return append([]byte(nil), unsafe.Slice(out.data, out.size)...), nil
}
