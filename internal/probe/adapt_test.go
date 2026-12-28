package probe

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSlim(t *testing.T) {
	d := os.Getenv("P2A_WINDOWS_DEPS")
	if d == "" {
		t.Skip("private dependencies")
	}
	h := sha256.New()
	var size countZip
	if e := SlimMySQL(filepath.Join(d, "mysql.zip"), io.MultiWriter(h, &size)); e != nil {
		t.Fatal(e)
	}
	if int64(size) != SlimMySQLBytes {
		t.Fatal("runtime size changed", size)
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != mysqlLiteSHA {
		t.Fatal("unexpected runtime hash")
	}
}
func TestGeneric(t *testing.T) {
	d := os.Getenv("P2A_GENERIC")
	if d == "" {
		t.Skip("mini-java and mini-db bundles")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	root := t.TempDir()
	cfg := Config{Bundle: filepath.Join(d, "mini-java"), JavaHome: os.Getenv("P2A_JAVA")}
	note := func(s string) { t.Log(s) }
	serve, stop := context.WithCancel(ctx)
	defer stop()
	reached := false
	if e := Persistent(serve, cfg, root, note, func(addr string) {
		defer stop()
		response, e := http.Get(addr + "/api/hello")
		if e != nil {
			t.Error(e)
			return
		}
		defer response.Body.Close()
		b, e := io.ReadAll(response.Body)
		if e != nil || !strings.Contains(string(b), "Project2App") {
			t.Error("HTTP response")
			return
		}
		reached = true
	}); e != nil || !reached {
		t.Fatalf("launch: %v", e)
	}
	id, e := Manage(root, "backup", "")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Manage(root, "restore", id); e != nil {
		t.Fatal(e)
	}
	cfg.Bundle = filepath.Join(d, "mini-db")
	cfg.MySQLHome = os.Getenv("P2A_MYSQL")
	if BeforeUpgrade(root, cfg.Bundle) == nil {
		t.Fatal("allowed incompatible upgrade")
	}
	root = t.TempDir()
	for _, want := range []string{"Hello", "Changed"} {
		e = persist(ctx, cfg, root, note, nil, func(i *instance) error {
			v, e := i.query(ctx, "p2a", i.app, "SELECT title FROM demo_db.demo_item WHERE id=1;")
			if e != nil || v != want {
				return fmt.Errorf("seed or restart %q %v", v, e)
			}
			_, e = i.query(ctx, "p2a", i.app, "UPDATE demo_db.demo_item SET title='Changed';")
			return e
		})
		if e != nil {
			t.Fatal(e)
		}
	}
}

type countZip int64

func (n *countZip) Write(p []byte) (int, error) { *n += countZip(len(p)); return len(p), nil }
