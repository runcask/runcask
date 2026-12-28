package main

import (
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

type trayClass struct {
	style                                    uint32
	callback                                 uintptr
	extra, windowExtra                       int32
	instance, icon, cursor, background, menu uintptr
	name                                     *uint16
}
type trayData struct {
	size               uint32
	window             uintptr
	id, flags, message uint32
	icon               uintptr
	tip                [128]uint16
	state, mask        uint32
	info               [256]uint16
	version            uint32
	title              [64]uint16
	infoFlags          uint32
	guid               syscall.GUID
	balloon            uintptr
}

func trayText(s string) *uint16 { v, _ := syscall.UTF16PtrFromString(s); return v }

// The hidden top-level window receives Explorer restarts as well as the
// notification icon's callback. All menu and window calls stay on its thread.
func startTray(title, iconFile string, reopen func(), quit func() bool) func() {
	user := syscall.NewLazyDLL("user32.dll")
	notify := syscall.NewLazyDLL("shell32.dll").NewProc("Shell_NotifyIconW")
	ready := make(chan uintptr, 1)
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(done)
		const callback = 0x8001
		instance, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
		var icon uintptr
		var ownIcon bool
		if iconFile != "" {
			// IMAGE_ICON=1, LR_LOADFROMFILE=0x10, LR_DEFAULTSIZE=0x40
			icon, _, _ = user.NewProc("LoadImageW").Call(0, uintptr(unsafe.Pointer(trayText(iconFile))), 1, 0, 0, 0x10|0x40)
			ownIcon = icon != 0
		}
		if icon == 0 {
			icon, _, _ = user.NewProc("LoadIconW").Call(instance, 1)
		}
		if icon == 0 {
			icon, _, _ = user.NewProc("LoadIconW").Call(0, 32512)
		}
		if ownIcon {
			defer user.NewProc("DestroyIcon").Call(icon)
		}
		data := trayData{id: 1, flags: 7, message: callback, icon: icon}
		data.size = uint32(unsafe.Sizeof(data))
		copy(data.tip[:127], syscall.StringToUTF16("Project2App · "+title))
		send := func(op uintptr) bool { ok, _, _ := notify.Call(op, uintptr(unsafe.Pointer(&data))); return ok != 0 }
		restart, _, _ := user.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(trayText("TaskbarCreated"))))
		popup := func(hwnd uintptr) {
			menu, _, _ := user.NewProc("CreatePopupMenu").Call()
			if menu == 0 {
				return
			}
			defer user.NewProc("DestroyMenu").Call(menu)
			add := user.NewProc("AppendMenuW")
			add.Call(menu, 0, 1, uintptr(unsafe.Pointer(trayText("打开工作台"))))
			add.Call(menu, 0, 2, uintptr(unsafe.Pointer(trayText("停止应用并退出工作台"))))
			var point [2]int32
			user.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&point)))
			user.NewProc("SetForegroundWindow").Call(hwnd)
			id, _, _ := user.NewProc("TrackPopupMenu").Call(menu, 0x102, uintptr(point[0]), uintptr(point[1]), 0, hwnd, 0)
			user.NewProc("PostMessageW").Call(hwnd, 0, 0, 0)
			if id == 1 {
				go reopen()
			}
			if id == 2 {
				if quit() {
					var tip [128]uint16
					copy(tip[:127], syscall.StringToUTF16("Project2App · 正在停止应用并退出…"))
					data.tip = tip
					send(1)
				} else {
					user.NewProc("MessageBoxW").Call(hwnd, uintptr(unsafe.Pointer(trayText("请先等待当前任务完成，再退出工作台。"))), uintptr(unsafe.Pointer(trayText("Project2App"))), 64)
				}
			}
		}
		handler := syscall.NewCallback(func(hwnd uintptr, msg uint32, w, l uintptr) uintptr {
			switch {
			case msg == callback:
				switch l {
				case 0x202:
					go reopen()
				case 0x205, 0x7b:
					popup(hwnd)
				}
			case restart != 0 && uintptr(msg) == restart && data.window != 0:
				send(0)
			case msg == 0x10:
				send(2)
				user.NewProc("DestroyWindow").Call(hwnd)
			case msg == 2:
				user.NewProc("PostQuitMessage").Call(0)
			default:
				v, _, _ := user.NewProc("DefWindowProcW").Call(hwnd, uintptr(msg), w, l)
				return v
			}
			return 0
		})
		class := trayClass{callback: handler, instance: instance, icon: icon, name: trayText("Project2App.Notification")}
		atom, _, _ := user.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&class)))
		if atom == 0 {
			ready <- 0
			return
		}
		defer user.NewProc("UnregisterClassW").Call(atom, instance)
		hwnd, _, _ := user.NewProc("CreateWindowExW").Call(0, atom, 0, 0, 0, 0, 0, 0, 0, 0, instance, 0)
		if hwnd == 0 {
			ready <- 0
			return
		}
		data.window = hwnd
		if !send(0) {
			user.NewProc("DestroyWindow").Call(hwnd)
			ready <- 0
			return
		}
		ready <- hwnd
		var msg [8]uintptr
		for {
			r, _, _ := user.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			user.NewProc("TranslateMessage").Call(uintptr(unsafe.Pointer(&msg)))
			user.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&msg)))
		}
	}()
	hwnd := <-ready
	if hwnd == 0 {
		user.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(trayText("系统托盘不可用。关闭浏览器后可双击快捷方式重新进入工作台并退出。"))), uintptr(unsafe.Pointer(trayText("Project2App"))), 64)
	}
	return func() {
		if hwnd != 0 {
			user.NewProc("PostMessageW").Call(hwnd, 0x10, 0, 0)
			select {
			case <-done:
			case <-time.After(2 * time.Second):
			}
		}
	}
}
