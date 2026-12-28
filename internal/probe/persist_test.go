package probe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLock(t *testing.T) {
	root := t.TempDir()
	end, e := locked(root)
	if e != nil {
		t.Fatal(e)
	}
	defer end()
	if _, e := locked(root); e == nil {
		t.Fatal("second instance accepted")
	}
}
func TestPersistentData(t *testing.T) {
	if os.Getenv("P2A_PERSIST") == "" {
		t.Skip("private fixture")
	}
	cfg := Config{Bundle: os.Getenv("P2A_FIXTURE"), JavaHome: os.Getenv("P2A_JAVA"), MySQLHome: os.Getenv("P2A_MYSQL"), Cache: os.Getenv("P2A_REDIS")}
	root := filepath.Join(t.TempDir(), "项目 空格")
	run := func(mode string) {
		t.Helper()
		e := persist(context.Background(), cfg, root, func(string) {}, nil, func(i *instance) error {
			u := filepath.Join(i.dir, "uploads")
			p := filepath.Join(u, "图片.txt")
			if mode == "write" {
				if _, e := i.admin("USE `ry-vue`; CREATE TABLE p2a_verify(id INT); INSERT INTO p2a_verify VALUES (18);"); e != nil {
					return e
				}
				os.MkdirAll(u, 0700)
				return os.WriteFile(p, []byte("v1"), 0600)
			}
			v, e := i.admin("SELECT id FROM `ry-vue`.p2a_verify;")
			b, _ := os.ReadFile(p)
			if e != nil || v != "18" || string(b) != "v1" {
				return errors.New("data missing after restart")
			}
			if mode == "change" {
				_, e = i.admin("UPDATE `ry-vue`.p2a_verify SET id=20;")
				if e != nil {
					return e
				}
				return os.WriteFile(p, []byte("v2"), 0600)
			}
			return nil
		})
		if e != nil {
			t.Fatal(e)
		}
	}
	run("write")
	id, e := Manage(root, "backup", "")
	if e != nil {
		t.Fatal(e)
	}
	result, err := VerifyBackup(t.Context(), root, id, cfg.Bundle)
	if err != nil || result.Engine != "MySQL" || result.Files < 3 || result.Bytes < 1 {
		t.Fatalf("C2C backup check: %+v %v", result, err)
	}
	if e := os.Rename(filepath.Join(root, "current"), filepath.Join(root, "previous-"+id)); e != nil {
		t.Fatal(e)
	}
	if err := BeforeUpgrade(root, cfg.Bundle); err == nil {
		t.Fatal("allowed an upgrade during interrupted restore")
	}
	if err := RecoverInterrupted(root, id); err != nil {
		t.Fatal(err)
	}
	run("change")
	if _, e = RestoreBackup(root, id, cfg.Bundle); e != nil {
		t.Fatal(e)
	}
	run("check")
	if _, e = Manage(root, "reset", ""); e != nil {
		t.Fatal(e)
	}
	if _, e = RestoreBackup(root, id, cfg.Bundle); e != nil {
		t.Fatal(e)
	}
	run("check")
}
