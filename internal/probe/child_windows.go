package probe

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
	"unsafe"
)

var kernel = syscall.NewLazyDLL("kernel32.dll")

const noWindow = 0x08000000
const suspended = 0x4

func prepareCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: noWindow}
}
func prepareService(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: noWindow | suspended}
}

// A console event is asynchronous. Studio must never join the console it signals.
// Run the short-lived sender in a separate copy of this executable.
func interruptService(cmd *exec.Cmd) bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	helper := exec.CommandContext(ctx, exe, "--p2a-stop-sibling", strconv.Itoa(cmd.Process.Pid))
	prepareCommand(helper)
	return helper.Run() == nil
}

func init() {
	if len(os.Args) != 3 || os.Args[1] != "--p2a-stop-sibling" {
		return
	}
	pid, e := strconv.ParseUint(os.Args[2], 10, 32)
	if e == nil && pid != 0 && sendInterrupt(uint32(pid)) {
		os.Exit(0)
	}
	os.Exit(1)
}

func sendInterrupt(pid uint32) bool {
	// Pin the process while validating its relationship to the sender.
	h, e := syscall.OpenProcess(syscall.SYNCHRONIZE, false, pid)
	if e != nil {
		return false
	}
	defer syscall.CloseHandle(h)
	snap, e := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if e != nil {
		return false
	}
	defer syscall.CloseHandle(snap)
	var item syscall.ProcessEntry32
	item.Size = uint32(unsafe.Sizeof(item))
	for e = syscall.Process32First(snap, &item); e == nil && item.ProcessID != pid; e = syscall.Process32Next(snap, &item) {
	}
	if e != nil || item.ParentProcessID == 0 || item.ParentProcessID != uint32(os.Getppid()) || pid == uint32(os.Getpid()) {
		return false
	}
	if state, _ := syscall.WaitForSingleObject(h, 0); state != syscall.WAIT_TIMEOUT {
		return false
	}
	kernel.NewProc("FreeConsole").Call()
	if ok, _, _ := kernel.NewProc("AttachConsole").Call(uintptr(pid)); ok == 0 {
		return false
	}
	defer kernel.NewProc("FreeConsole").Call()
	if ok, _, _ := kernel.NewProc("SetConsoleCtrlHandler").Call(0, 1); ok == 0 {
		return false
	}
	// Do not broadcast if another process has joined the private service console.
	var ids [3]uint32
	n, _, _ := kernel.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&ids[0])), 3)
	if n != 2 || !(ids[0] == pid && ids[1] == uint32(os.Getpid()) || ids[1] == pid && ids[0] == uint32(os.Getpid())) {
		return false
	}
	ok, _, _ := kernel.NewProc("GenerateConsoleCtrlEvent").Call(0, 0)
	return ok != 0
}

// os/exec closes the initial thread handle after CreateProcess. While the
// application is suspended its primary thread is the only normal thread.
func resumeService(pid uint32) error {
	snap, e := syscall.CreateToolhelp32Snapshot(0x4, 0)
	if e != nil {
		return e
	}
	defer syscall.CloseHandle(snap)
	var entry struct{ Size, Usage, ID, Owner, Base, Delta, Flags uint32 }
	entry.Size = uint32(unsafe.Sizeof(entry))
	next := kernel.NewProc("Thread32First")
	for {
		ok, _, err := next.Call(uintptr(snap), uintptr(unsafe.Pointer(&entry)))
		if ok == 0 {
			return err
		}
		if entry.Owner == pid {
			h, _, err := kernel.NewProc("OpenThread").Call(0x2, 0, uintptr(entry.ID))
			if h == 0 {
				return err
			}
			count, _, err := kernel.NewProc("ResumeThread").Call(h)
			syscall.CloseHandle(syscall.Handle(h))
			if uint32(count) == 0xffffffff {
				return err
			}
			if count == 1 {
				return nil
			}
			if count > 1 {
				return errors.New("服务仍处于挂起状态")
			}
		}
		entry.Size = uint32(unsafe.Sizeof(entry))
		next = kernel.NewProc("Thread32Next")
	}
}

func guardService(cmd *exec.Cmd) (func(), error) {
	job, _, err := kernel.NewProc("CreateJobObjectW").Call(0, 0)
	if job == 0 {
		return nil, err
	}
	closeJob := func() { syscall.CloseHandle(syscall.Handle(job)) }
	// JOBOBJECT_EXTENDED_LIMIT_INFORMATION on the supported x64 Windows target.
	var limits struct {
		CPU   [2]int64
		Flags uint32
		Rest  [124]byte
	}
	limits.Flags = 0x2000
	ok, _, err := kernel.NewProc("SetInformationJobObject").Call(job, 9, uintptr(unsafe.Pointer(&limits)), unsafe.Sizeof(limits))
	if ok == 0 {
		closeJob()
		return nil, err
	}
	proc, e := syscall.OpenProcess(0x0101, false, uint32(cmd.Process.Pid))
	if e != nil {
		closeJob()
		return nil, e
	}
	defer syscall.CloseHandle(proc)
	ok, _, err = kernel.NewProc("AssignProcessToJobObject").Call(job, uintptr(proc))
	if ok == 0 {
		closeJob()
		return nil, err
	}
	if e = resumeService(uint32(cmd.Process.Pid)); e != nil {
		closeJob()
		return nil, e
	}
	return closeJob, nil
}
func checkPGUser() error {
	token, e := syscall.OpenCurrentProcessToken()
	if e != nil {
		return e
	}
	defer token.Close()
	var elevated, n uint32
	if e = syscall.GetTokenInformation(token, 20, (*byte)(unsafe.Pointer(&elevated)), 4, &n); e != nil {
		return e
	}
	if elevated != 0 {
		return errors.New("POSTGRES 请退出后使用普通用户启动，不要选择以管理员身份运行")
	}
	return nil
}
