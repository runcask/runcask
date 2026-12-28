package probe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCancelFirstLaunch(t *testing.T) {
	suite := os.Getenv("P2A_SUITE")
	if suite == "" {
		t.Skip("requires HTTP8 sample")
	}
	cfg := Config{Bundle: filepath.Join(suite, "http8")}
	for _, stage := range []string{"校验应用文件", "首次准备独立数据目录"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			dir := t.TempDir()
			err := Persistent(ctx, cfg, dir, func(msg string) {
				if msg == stage {
					cancel()
				}
			}, func(string) { t.Error("unexpected ready"); cancel() })
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if _, err = os.Stat(filepath.Join(dir, "current")); !os.IsNotExist(err) {
				t.Fatal("first launch published data")
			}
			if files, err := filepath.Glob(filepath.Join(dir, ".init-*")); err != nil || len(files) > 0 {
				t.Fatalf("temporary data left %v %v", files, err)
			}
		})
	}
}
