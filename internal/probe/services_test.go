package probe

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"project2app/internal/jvm"
	"strings"
	"testing"
	"time"
)

func TestServiceGroup(t *testing.T) {
	base := os.Getenv("P2A_LAB")
	if base == "" {
		t.Skip("needs service-group build")
	}
	cfg := Config{Bundle: filepath.Join(base, "group"), JavaHome: jvm.Home(17, "")}
	root := t.TempDir()
	for range 2 {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		hit := false
		e := Persistent(ctx, cfg, root, func(msg string) { t.Log(msg) }, func(addr string) {
			defer cancel()
			for path, want := range map[string]string{"/": "portal -> stock -> prices 19.00", "/inventory/": "stock -> prices 19.00", "/inventory/health": "stock"} {
				res, e := (&http.Client{Timeout: 5 * time.Second}).Get(addr + path)
				if e != nil {
					t.Error(e)
					return
				}
				b, _ := io.ReadAll(res.Body)
				res.Body.Close()
				if string(b) != want {
					t.Errorf("%s unexpected response %q", path, b)
				}
			}
			hit = true
		})
		cancel()
		if e != nil || !hit {
			t.Fatalf("service group startup: %v", e)
		}
		entries, _ := os.ReadDir(filepath.Join(root, "current"))
		for _, f := range entries {
			if strings.HasPrefix(f.Name(), ".service-") {
				t.Fatal("orphan directory")
			}
		}
	}
}

func TestServiceStartupInterrupted(t *testing.T) {
	base := os.Getenv("P2A_LAB")
	if base == "" {
		t.Skip("needs service-group build")
	}
	cfg := Config{Bundle: filepath.Join(base, "group"), JavaHome: jvm.Home(17, "")}
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	interrupted := false
	err := Persistent(ctx, cfg, root, func(msg string) {
		if strings.HasPrefix(msg, "启动服务 stock") {
			interrupted = true
			cancel()
		}
	}, func(string) { t.Error("premature startup"); cancel() })
	if !interrupted || err == nil {
		t.Fatal("did not stop during dependent startup", err)
	}
	paths, err := filepath.Glob(filepath.Join(root, "current", ".service-*"))
	if err != nil || len(paths) != 0 {
		t.Fatal("child directories left behind")
	}
}
