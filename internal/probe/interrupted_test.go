package probe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func pendingFixture(t *testing.T) (string, string, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "用户 [sample]")
	current := filepath.Join(root, "current")
	for _, name := range []string{"data", "uploads", "logs"} {
		if err := os.MkdirAll(filepath.Join(current, name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(current, name, "demo"), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := saveState(current, state{random(), random(), schemaHash(noDB)}); err != nil {
		t.Fatal(err)
	}
	id, err := Manage(root, "backup", "")
	if err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(root, "previous-"+id)
	if err = os.Rename(current, old); err != nil {
		t.Fatal(err)
	}
	return root, id, old
}
func TestRecoverInterrupted(t *testing.T) {
	root, id, old := pendingFixture(t)
	if chosen, found := Interrupted(root); !found || id != chosen {
		t.Fatal(chosen)
	}
	if _, err := Manage(root, "restore", id); !errors.Is(err, interruptedError) {
		t.Fatal(err)
	}
	unlock, err := Lock(root)
	if err != nil {
		t.Fatal(err)
	}
	if RecoverInterrupted(root, id) == nil {
		t.Fatal("bypassed lock")
	}
	unlock()
	if RecoverInterrupted(root, "../"+id) == nil {
		t.Fatal("wrong ID")
	}
	if err := RecoverInterrupted(root, id); err != nil {
		t.Fatal(err)
	}
	if _, found := Interrupted(root); found || RecoverInterrupted(root, id) == nil || realDir(old) {
		t.Fatal("repeated recovery")
	}
	for _, name := range []string{"data", "uploads", "logs"} {
		b, e := os.ReadFile(filepath.Join(root, "current", name, "demo"))
		if e != nil || string(b) != name {
			t.Fatal(name)
		}
	}
	if len(Backups(root)) != 1 {
		t.Fatal("backup lost")
	}
}
func TestRefuseUnsafeRecovery(t *testing.T) {
	for _, mode := range []string{"pid", "ambiguous", "changed", "existing", "missing-digest", "link"} {
		t.Run(mode, func(t *testing.T) {
			root, id, old := pendingFixture(t)
			var err error
			switch mode {
			case "pid":
				err = os.WriteFile(filepath.Join(old, "db.pid"), []byte("active"), 0600)
			case "ambiguous":
				err = os.Mkdir(filepath.Join(root, "previous-unknown"), 0700)
			case "changed":
				err = os.WriteFile(filepath.Join(old, "uploads", "demo"), []byte("changed"), 0600)
			case "existing":
				err = os.Mkdir(filepath.Join(root, "current"), 0700)
			case "missing-digest":
				err = os.Remove(filepath.Join(root, "backups", id, "sha256"))
			case "link":
				err = os.Symlink(t.TempDir(), filepath.Join(old, "data", "outside"))
			}
			if err != nil {
				t.Fatal(err)
			}
			if RecoverInterrupted(root, id) == nil || !realDir(old) {
				t.Fatal("unsafe recovery")
			}
			if mode != "existing" && realDir(filepath.Join(root, "current")) {
				t.Fatal("changed live data")
			}
		})
	}
}
func TestVerificationCancellationAndDamage(t *testing.T) {
	root, id, _ := pendingFixture(t)
	if err := RecoverInterrupted(root, id); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := VerifyBackup(ctx, root, id, "unused"); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if _, e := VerifyBackup(t.Context(), root, "../"+id, "unused"); e == nil {
		t.Fatal("unchecked id")
	}
	file := filepath.Join(root, "backups", id, "snapshot", "uploads", "demo")
	if e := os.WriteFile(file, []byte("bad"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := VerifyBackup(t.Context(), root, id, "unused"); e == nil || e.Error() != "备份摘要不符，文件可能损坏或被改动" {
		t.Fatal(e)
	}
	if _, e := RestoreBackup(root, id, "unused"); e == nil {
		t.Fatal("restored modified upload")
	}
	if len(Backups(root)) != 1 {
		t.Fatal("changed backup count")
	}
}
func TestRestoreCapacity(t *testing.T) {
	root, id, old := pendingFixture(t)
	before, err := coldBytes(t.Context(), old)
	if err != nil || before <= 0 {
		t.Fatal(err)
	}
	if n, e := restoreBytes(t.Context(), root, before); e != nil || n != before {
		t.Fatal(n, e)
	}
	if e := RecoverInterrupted(root, id); e != nil {
		t.Fatal(e)
	}
	if n, e := restoreBytes(t.Context(), root, before); e != nil || n != 2*before {
		t.Fatal(n, e)
	}
	if _, e := restoreBytes(t.Context(), root, 1<<63-1); e == nil {
		t.Fatal("size overflow")
	}
}
