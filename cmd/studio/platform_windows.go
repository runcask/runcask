//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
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

func chooseFolder(ctx context.Context) (string, error) {
	ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	script := `[Console]::OutputEncoding=[System.Text.Encoding]::UTF8; Add-Type -AssemblyName System.Windows.Forms; $d = New-Object System.Windows.Forms.FolderBrowserDialog; $d.Description = '选择 Java 项目根目录或存放 JAR 的文件夹'; $d.ShowNewFolderButton = $false; if ($d.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) { [Console]::Write($d.SelectedPath) }`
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
