package disk

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLockExclusiveAndReacquire(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), ".test.lock")
	// Pre-create a stale lock file (as left behind after a crash/SIGKILL).
	if err := os.WriteFile(lockPath, nil, 0600); err != nil {
		t.Fatal(err)
	}
	unlock, err := Lock(lockPath)
	if err != nil {
		t.Fatalf("stale lock file blocked acquisition: %v", err)
	}
	if _, err := Lock(lockPath); !errors.Is(err, ErrLocked) {
		unlock()
		t.Fatalf("expected ErrLocked while held, got %v", err)
	}
	unlock()
	unlock2, err := Lock(lockPath)
	if err != nil {
		t.Fatalf("failed to reacquire released lock: %v", err)
	}
	unlock2()
}
