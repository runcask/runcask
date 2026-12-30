package update

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSwapRollback(t *testing.T) {
	a, b, c := t.TempDir(), t.TempDir(), t.TempDir()
	for _, f := range []string{"a", "b", "other"} {
		if e := os.WriteFile(filepath.Join(a, f), []byte("old"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.WriteFile(filepath.Join(b, "a"), []byte("new"), 0600); e != nil {
		t.Fatal(e)
	}
	items := []macSwapItem{
		{name: "a", hadPrior: true, hasFresh: true},
		{name: "b", hadPrior: true, hasFresh: true},
	}
	if swapMac(a, b, c, items, func() error { return nil }) == nil {
		t.Fatal("expected missing file")
	}
	if e := os.WriteFile(filepath.Join(b, "b"), []byte("new"), 0600); e != nil {
		t.Fatal(e)
	}
	fail := errors.New("post-install verification")
	if e := swapMac(a, b, c, items, func() error { return fail }); !errors.Is(e, fail) {
		t.Fatal("missing final check", e)
	}
	for _, name := range []string{"a", "b", "other"} {
		v, e := os.ReadFile(filepath.Join(a, name))
		if e != nil || string(v) != "old" {
			t.Fatal(name, e)
		}
	}
}
