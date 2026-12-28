//go:build !windows

package probe

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func TestColdPermissions(t *testing.T) {
	if os.Getenv("P2A_UMASK_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestColdPermissions$")
		cmd.Env = append(os.Environ(), "P2A_UMASK_CHILD=1")
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("%v %s", e, out)
		}
		return
	}
	defer syscall.Umask(syscall.Umask(0022))
	root := t.TempDir()
	current := filepath.Join(root, "current")
	if e := os.MkdirAll(filepath.Join(current, "data"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := saveState(current, state{random(), random(), "fixture"}); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(current, "data", "mysql.ibd"), []byte("demo"), 0600); e != nil {
		t.Fatal(e)
	}
	id, e := Manage(root, "backup", "")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Manage(root, "restore", id); e != nil {
		t.Fatal(e)
	}
	for _, dir := range []string{current, filepath.Join(root, "backups", id, "snapshot")} {
		for _, name := range []string{"data", "state.bin", "data/mysql.ibd"} {
			st, err := os.Stat(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			if st.Mode().Perm()&0077 != 0 {
				t.Errorf("%s permissions: %o", name, st.Mode().Perm())
			}
		}
	}
}
