package release

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestSpaceCheck(t *testing.T) {
	s := Estimate{Peak: 100, Free: 99}
	if s.Check() != nil {
		t.Fatal("unknown space blocked")
	}
	s.Known = true
	if s.Check() == nil {
		t.Fatal("full disk ignored")
	}
	s.Free = 100
	if s.Check() != nil {
		t.Fatal("exact fit")
	}
	s.Missing = []string{"runtime.zip"}
	if s.Check() == nil {
		t.Fatal("missing file ignored")
	}
}
func TestInterruptedExport(t *testing.T) {
	suite := os.Getenv("P2A_SUITE")
	deps := os.Getenv("P2A_WINDOWS_DEPS")
	if suite == "" || deps == "" {
		t.Skip("requires sample and windows dependencies")
	}
	for _, step := range []int{2, 4, 5} {
		t.Run(fmt.Sprint(step), func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			err := PublishContext(ctx, filepath.Join(suite, "../bin"), filepath.Join(suite, "http8"), deps, filepath.Join(dir, "test.exe"), Product{ID: "p-6874747008000001", Title: "HTTP8", Version: "1.0"}, "", false, func(i int, _ string) {
				if i == step {
					cancel()
				}
			})
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) > 0 {
				t.Fatalf("leftovers %v %v", entries, err)
			}
		})
	}
}

func TestSignFailsClosed(t *testing.T) {
	t.Setenv("P2A_SIGN_PFX", "")
	t.Setenv("P2A_SIGN_PASSFILE", "")
	dir := t.TempDir()
	if SigningReady() {
		t.Fatal("no certificate configured")
	}
	if PublishWithSigning(context.Background(), "", "", "", filepath.Join(dir, "package.exe"), DefaultProduct(), "", false, true, nil) == nil {
		t.Fatal("unsigned fallback")
	}
	entries, e := os.ReadDir(dir)
	if e != nil || len(entries) != 0 {
		t.Fatal("unexpected output")
	}
}
