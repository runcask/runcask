package disk

import (
	"fmt"
	"syscall"
	"testing"
	"time"
)

func TestRenameSharingRetry(t *testing.T) {
	for _, n := range []int{5, 32, 33, 2} {
		var elapsed time.Duration
		attempts := 0
		e := retryRename(func() error {
			attempts++
			if attempts == 4 {
				return nil
			}
			return fmt.Errorf("wrapped: %w", syscall.Errno(n))
		}, func(d time.Duration) { elapsed += d })
		if n == 2 {
			if e == nil || attempts != 1 {
				t.Fatal("retried non-sharing error")
			}
		} else if e != nil || elapsed != 350*time.Millisecond {
			t.Fatal(n, e, elapsed)
		}
	}
	var elapsed time.Duration
	if retryRename(func() error { return syscall.Errno(32) }, func(d time.Duration) { elapsed += d }) == nil || elapsed != 9*time.Second {
		t.Fatal(elapsed)
	}
}
