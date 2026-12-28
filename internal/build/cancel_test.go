//go:build darwin || linux

package build

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"
)

func TestStopBuildGroup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "sleep 10 & wait")
	if err := runCommand(ctx, cmd, "MAVEN"); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 3*time.Second {
		t.Fatalf("slow or wrong cancellation %v after %v", err, time.Since(start))
	}
}
