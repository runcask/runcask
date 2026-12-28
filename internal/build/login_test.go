package build

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestCleanLogin(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "src/views/login.vue")
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	data := []byte("const loginForm = ref({\n  username: 'example',\n  password: 'example',\n})\nconst other={username:'keep'}")
	if e := os.WriteFile(path, data, 0600); e != nil {
		t.Fatal(e)
	}
	if e := cleanLogin(dir); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(path)
	if e != nil || bytes.Contains(b, []byte("example")) || !bytes.Contains(b, []byte("'keep'")) {
		t.Fatal("unexpected sanitization")
	}
}
