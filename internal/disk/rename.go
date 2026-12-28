package disk

import (
	"errors"
	"os"
	"runtime"
	"syscall"
	"time"
)

// Rename retries transient Windows sharing violations. Once the original
// directory is set aside, rollback must work even if the caller has cancelled.
func Rename(from, to string) error {
	if runtime.GOOS != "windows" {
		return os.Rename(from, to)
	}
	return retryRename(func() error { return os.Rename(from, to) }, time.Sleep)
}
func retryRename(move func() error, sleep func(time.Duration)) error {
	remaining := 9 * time.Second
	for delay := 50 * time.Millisecond; ; delay = min(2*delay, time.Second) {
		e := move()
		if e == nil || remaining <= 0 || !(errors.Is(e, syscall.Errno(5)) || errors.Is(e, syscall.Errno(32)) || errors.Is(e, syscall.Errno(33))) {
			return e
		}
		pause := min(delay, remaining)
		sleep(pause)
		remaining -= pause
	}
}
