package probe

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCancelBeforeColdSwap(t *testing.T) {
	root := t.TempDir()
	cur := filepath.Join(root, "current")
	if e := os.MkdirAll(filepath.Join(cur, "data"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := saveState(cur, state{random(), random(), "fixture"}); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(cur, "data", "mysql.ibd")
	if e := os.WriteFile(file, []byte("a"), 0600); e != nil {
		t.Fatal(e)
	}
	id, e := Manage(root, "backup", "")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(file, []byte("b"), 0600); e != nil {
		t.Fatal(e)
	}
	for _, what := range []string{"restore", "reset"} {
		saved, e := ManageContext(t.Context(), root, what, id, "", func() error { return context.Canceled })
		if e != context.Canceled || saved == "" {
			t.Fatal(what, e)
		}
		if b, e := os.ReadFile(file); e != nil || string(b) != "b" {
			t.Fatal("switched data")
		}
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if _, e := ManageContext(ctx, root, "backup", "", "", nil); e != context.Canceled {
		t.Fatal(e)
	}
}
func TestProtectCurrent(t *testing.T) {
	root := t.TempDir()
	current := filepath.Join(root, "current")
	if e := os.MkdirAll(filepath.Join(current, "data"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := saveState(current, state{random(), random(), "fixture"}); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(current, "data", "mysql.ibd")
	if e := os.WriteFile(file, []byte("original"), 0600); e != nil {
		t.Fatal(e)
	}
	id, e := Manage(root, "backup", "")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(root, "backups", id, "snapshot", "data", "mysql.ibd"), []byte("broken"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = Manage(root, "restore", id); e == nil || !strings.Contains(e.Error(), "摘要") {
		t.Fatal("bad snapshot accepted", e)
	}
	if e = os.WriteFile(filepath.Join(current, "db.pid"), []byte("active"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = Manage(root, "reset", ""); e == nil {
		t.Fatal("live reset")
	}
	if b, e := os.ReadFile(file); e != nil || string(b) != "original" {
		t.Fatal("data changed")
	}
	if dir := os.Getenv("P2A_FIXTURE"); dir != "" {
		if e = BeforeUpgrade(root, dir); e == nil || !strings.Contains(e.Error(), "初始化脚本") {
			t.Fatal("accepted different schema", e)
		}
	}
}
