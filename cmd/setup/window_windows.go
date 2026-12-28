package main

import (
	"encoding/binary"
	"os/exec"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

func separateWindow(cmd *exec.Cmd) { hide(cmd) }
func hide(cmd *exec.Cmd)           { cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }

var ui = syscall.NewLazyDLL("user32.dll")

func wide(s string) *uint16 { v, _ := syscall.UTF16PtrFromString(s); return v }
func init() {
	if set := ui.NewProc("SetProcessDpiAwarenessContext"); set.Find() == nil {
		set.Call(^uintptr(3))
	} else {
		ui.NewProc("SetProcessDPIAware").Call()
	}
}
func dialog(title, text string, kind int) int {
	r, _, _ := ui.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(wide(text))), uintptr(unsafe.Pointer(wide(title))), uintptr(kind))
	return int(r)
}
func nativeWelcome(ico []byte, caption, body string, kind int) int {
	// Use the icon directory instead of assuming the first image has a fixed size.
	if len(ico) < 22 {
		return dialog(caption, body, kind|info)
	}
	off := int(binary.LittleEndian.Uint32(ico[18:22]))
	n := int(binary.LittleEndian.Uint32(ico[14:18]))
	if off < 22 || n < 1 || off > len(ico)-n {
		return dialog(caption, body, kind|info)
	}
	icon, _, _ := ui.NewProc("CreateIconFromResourceEx").Call(uintptr(unsafe.Pointer(&ico[off])), uintptr(n), 1, 0x30000, 48, 48, 0)
	if icon == 0 {
		return dialog(caption, body, kind|info)
	}
	defer ui.NewProc("DestroyIcon").Call(icon)
	// TaskDialogIndirect uses a one-byte packed TASKDIALOGCONFIG on Windows x64.
	var config [160]byte
	u32 := func(off int, v uint32) { binary.LittleEndian.PutUint32(config[off:], v) }
	ptr := func(off int, v uintptr) { binary.LittleEndian.PutUint64(config[off:], uint64(v)) }
	title, text := wide(caption), wide(body)
	u32(0, uint32(len(config)))
	u32(20, 0x2|0x8|0x01000000)
	u32(24, welcomeButtons(kind))
	ptr(36, icon)
	ptr(28, uintptr(unsafe.Pointer(title)))
	ptr(44, uintptr(unsafe.Pointer(title)))
	ptr(52, uintptr(unsafe.Pointer(text)))
	proc := syscall.NewLazyDLL("comctl32.dll").NewProc("TaskDialogIndirect")
	if proc.Find() != nil {
		return dialog(caption, body, kind|info)
	}
	var button int32
	hr, _, _ := proc.Call(uintptr(unsafe.Pointer(&config)), uintptr(unsafe.Pointer(&button)), 0, 0)
	runtime.KeepAlive(title)
	runtime.KeepAlive(text)
	if int32(hr) < 0 {
		return dialog(caption, body, kind|info)
	}
	return int(button)
}
func working(title, label, accent string, task func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	metric := ui.NewProc("GetSystemMetrics")
	w, _, _ := metric.Call(0)
	h, _, _ := metric.Call(1)
	dpi := uintptr(96)
	if p := ui.NewProc("GetDpiForSystem"); p.Find() == nil {
		dpi, _, _ = p.Call()
	}
	scale := func(v uintptr) uintptr { return v * dpi / 96 }
	width, height := min(w, scale(500)), min(h, scale(161))
	if width <= scale(110) || height < scale(130) {
		return task()
	}
	controls := syscall.NewLazyDLL("comctl32.dll")
	icc := [2]uint32{8, 0x20}
	controls.NewProc("InitCommonControlsEx").Call(uintptr(unsafe.Pointer(&icc)))
	create := ui.NewProc("CreateWindowExW")
	// Use the system dialog class as a container. Its caption never draws in the client area.
	window, _, _ := create.Call(0x40000, uintptr(unsafe.Pointer(wide("#32770"))), uintptr(unsafe.Pointer(wide(title))), 0x80c00000, (w-width)/2, (h-height)/2, width, height, 0, 0, 0, 0)
	if window == 0 {
		return task()
	}
	gdi := syscall.NewLazyDLL("gdi32.dll")
	font, _, _ := gdi.NewProc("CreateFontW").Call(0-scale(15), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(wide("Microsoft YaHei UI"))))
	if font != 0 {
		defer gdi.NewProc("DeleteObject").Call(font)
	}
	defer ui.NewProc("DestroyWindow").Call(window)
	msgLabel, _, _ := create.Call(0, uintptr(unsafe.Pointer(wide("STATIC"))), uintptr(unsafe.Pointer(wide(label))), 0x50000080, scale(22), scale(17), width-scale(64), scale(42), window, 0, 0, 0)
	send := ui.NewProc("SendMessageW")
	if msgLabel != 0 && font != 0 {
		send.Call(msgLabel, 0x30, font, 1)
	}
	bar, _, _ := create.Call(0, uintptr(unsafe.Pointer(wide("msctls_progress32"))), 0, 0x50000008, scale(22), scale(68), width-scale(64), scale(14), window, 0, 0, 0)
	if bar != 0 {
		if theme := syscall.NewLazyDLL("uxtheme.dll").NewProc("SetWindowTheme"); theme.Find() == nil {
			blank := wide("")
			theme.Call(bar, uintptr(unsafe.Pointer(blank)), uintptr(unsafe.Pointer(blank)))
			send.Call(bar, 0x409, 0, progressColor(accent))
		}
		send.Call(bar, 0x40a, 1, 35)
	}
	ui.NewProc("ShowWindow").Call(window, 5)
	ui.NewProc("UpdateWindow").Call(window)
	peek := ui.NewProc("PeekMessageW")
	dispatch := ui.NewProc("DispatchMessageW")
	done := make(chan error, 1)
	go func() { done <- task() }()
	ticker := time.NewTicker(35 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case e := <-done:
			return e
		case <-ticker.C:
			var msg [12]uintptr
			for {
				ok, _, _ := peek.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1)
				if ok == 0 {
					break
				}
				if uint32(msg[1]) != 0x10 {
					dispatch.Call(uintptr(unsafe.Pointer(&msg)))
				}
			}
		}
	}
}
