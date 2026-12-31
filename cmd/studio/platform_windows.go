//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

func builderDataRoot() string {
	if local := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(local) {
		return filepath.Join(local, "Runcask-Studio")
	}
	if cfg, err := os.UserConfigDir(); err == nil && cfg != "" {
		return filepath.Join(cfg, "Runcask-Studio")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "AppData", "Local", "Runcask-Studio")
}

// Win32 COM GUID & vtable definitions for Vista+ modern Explorer folder picker (IFileOpenDialog).
type comGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	clsidFileOpenDialog = comGUID{0xDC1C5A9C, 0xE88A, 0x4DDE, [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iidIFileOpenDialog  = comGUID{0x42F85136, 0xDB7E, 0x439C, [8]byte{0x85, 0xF1, 0xE4, 0x07, 0x5D, 0x13, 0x5F, 0xC8}}

	modOle32             = syscall.NewLazyDLL("ole32.dll")
	procCoInitializeEx   = modOle32.NewProc("CoInitializeEx")
	procCoUninitialize   = modOle32.NewProc("CoUninitialize")
	procCoCreateInstance = modOle32.NewProc("CoCreateInstance")
	procCoTaskMemFree    = modOle32.NewProc("CoTaskMemFree")
)

type comObject struct {
	vtbl *[32]uintptr
}

func (o *comObject) release() {
	if o != nil {
		syscall.SyscallN(o.vtbl[2], uintptr(unsafe.Pointer(o)))
	}
}

func createModernFolderDialog(title string) (*comObject, func(), error) {
	const (
		coinitApartmentThreaded = 0x2
		coinitDisableOle1DDE    = 0x4
		clsctxInprocServer      = 0x1
		fosNoChangeDir          = 0x00000008
		fosPickFolders          = 0x00000020
		fosForceFileSystem      = 0x00000040
		fosPathMustExist        = 0x00000800
		sOK                     = 0x00000000
		sFalse                  = 0x00000001
		rpcEChangedMode         = 0x80010106
	)
	hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded|coinitDisableOle1DDE)
	hr32 := uint32(hr)
	needUninit := hr32 == sOK || hr32 == sFalse
	if !needUninit && hr32 != rpcEChangedMode {
		return nil, nil, errors.New("COM init failed")
	}
	cleanup := func() {
		if needUninit {
			procCoUninitialize.Call()
		}
	}
	var dlg *comObject
	hr, _, _ = procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidFileOpenDialog)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIFileOpenDialog)),
		uintptr(unsafe.Pointer(&dlg)),
	)
	if int32(hr) < 0 || dlg == nil {
		cleanup()
		return nil, nil, errors.New("IFileOpenDialog unavailable")
	}

	var opts uint32
	hr, _, _ = syscall.SyscallN(dlg.vtbl[10], uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(&opts))) // GetOptions
	if int32(hr) < 0 {
		dlg.release()
		cleanup()
		return nil, nil, errors.New("GetOptions failed")
	}
	opts |= fosPickFolders | fosForceFileSystem | fosPathMustExist | fosNoChangeDir
	hr, _, _ = syscall.SyscallN(dlg.vtbl[9], uintptr(unsafe.Pointer(dlg)), uintptr(opts)) // SetOptions
	if int32(hr) < 0 {
		dlg.release()
		cleanup()
		return nil, nil, errors.New("SetOptions failed")
	}
	if titlePtr, err := syscall.UTF16PtrFromString(title); err == nil {
		syscall.SyscallN(dlg.vtbl[17], uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(titlePtr))) // SetTitle
	}
	return dlg, func() {
		dlg.release()
		cleanup()
	}, nil
}

func chooseFolderModern(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	type result struct {
		path string
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		dlg, done, err := createModernFolderDialog("选择 Java、Python、Node.js 项目根目录或存放 JAR、WAR 的文件夹")
		if err != nil {
			ch <- result{"", err}
			return
		}
		defer done()

		const (
			hrErrorCancelled = 0x800704C7
			sigdnFileSysPath = 0x80058000
		)
		hr, _, _ := syscall.SyscallN(dlg.vtbl[3], uintptr(unsafe.Pointer(dlg)), 0) // IModalWindow::Show
		if uint32(hr) == hrErrorCancelled {
			ch <- result{"", errors.New("canceled")}
			return
		}
		if int32(hr) < 0 {
			ch <- result{"", errors.New("dialog show failed")}
			return
		}
		var item *comObject
		hr, _, _ = syscall.SyscallN(dlg.vtbl[20], uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(&item))) // GetResult
		if int32(hr) < 0 || item == nil {
			ch <- result{"", errors.New("dialog result failed")}
			return
		}
		defer item.release()

		var pszPath *uint16
		hr, _, _ = syscall.SyscallN(item.vtbl[5], uintptr(unsafe.Pointer(item)), sigdnFileSysPath, uintptr(unsafe.Pointer(&pszPath))) // IShellItem::GetDisplayName
		if int32(hr) < 0 || pszPath == nil {
			ch <- result{"", errors.New("dialog display name failed")}
			return
		}
		defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(pszPath)))
		chosen := strings.TrimSpace(syscall.UTF16ToString(unsafe.Slice(pszPath, 32768)))
		if chosen == "" {
			ch <- result{"", errors.New("canceled")}
			return
		}
		ch <- result{filepath.Clean(chosen), nil}
	}()
	select {
	case r := <-ch:
		return r.path, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func chooseFolderPowerShell(ctx context.Context) (string, error) {
	ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	script := `[Console]::OutputEncoding=[System.Text.Encoding]::UTF8; Add-Type -AssemblyName System.Windows.Forms; $d = New-Object System.Windows.Forms.FolderBrowserDialog; $d.Description = '选择 Java、Python、Node.js 项目根目录或存放 JAR、WAR 的文件夹'; $d.ShowNewFolderButton = $false; if ($d.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) { [Console]::Write($d.SelectedPath) }`
	cmd := exec.CommandContext(ctx, ps, "-NoProfile", "-NonInteractive", "-STA", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	chosen := strings.TrimSpace(string(out))
	if chosen == "" {
		return "", errors.New("canceled")
	}
	return filepath.Clean(chosen), nil
}

func chooseFolder(ctx context.Context) (string, error) {
	chosen, err := chooseFolderModern(ctx)
	if err == nil || err.Error() == "canceled" || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return chosen, err
	}
	return chooseFolderPowerShell(ctx)
}

func revealPath(path string) error {
	explorer := filepath.Join(os.Getenv("SystemRoot"), "explorer.exe")
	cmd := exec.Command(explorer, "/select,"+filepath.Clean(path))
	if e := cmd.Start(); e != nil {
		return e
	}
	go cmd.Wait()
	return nil
}

// SHFILEOPSTRUCTW on 64-bit Windows (default 8-byte struct packing).
type shFileOpStructW struct {
	hwnd                  uintptr
	wFunc                 uint32
	_                     uint32
	pFrom                 *uint16
	pTo                   *uint16
	fFlags                uint16
	fAnyOperationsAborted int32
	hNameMappings         uintptr
	lpszProgressTitle     *uint16
}

const (
	trashMoveIsReversible = false
	trashLabel            = "回收站"
)

func trashStagedFolder(_ context.Context, _, dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return dir, err
	}
	// pFrom must be double-NUL-terminated UTF-16.
	encoded := append(utf16.Encode([]rune(abs)), 0, 0)
	const (
		foDelete          = 0x0003
		fofSilent         = 0x0004
		fofNoConfirmation = 0x0010
		fofAllowUndo      = 0x0040
		fofNoErrorUI      = 0x0400
	)
	op := shFileOpStructW{
		wFunc:  foDelete,
		pFrom:  &encoded[0],
		fFlags: fofAllowUndo | fofNoConfirmation | fofNoErrorUI | fofSilent,
	}
	shell32 := syscall.NewLazyDLL("shell32.dll")
	ret, _, _ := shell32.NewProc("SHFileOperationW").Call(uintptr(unsafe.Pointer(&op)))
	if ret != 0 || op.fAnyOperationsAborted != 0 {
		return dir, errors.New("系统未能移动到回收站，请检查磁盘及权限。若文件未复原，请检查回收站或输出目录中的 Runcask 文件夹")
	}
	if _, statErr := os.Stat(abs); statErr == nil {
		return dir, errors.New("系统未能将暂存目录移入回收站，请检查回收站设置或磁盘权限")
	}
	return "", nil
}
