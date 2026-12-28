package release

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompression(t *testing.T) {
	for _, s := range []string{"a.PNG", "deps/jre.zip", "a.gz", "a.woff2"} {
		if packageMethod(s) != zip.Store {
			t.Fatal(s)
		}
	}
	for _, s := range []string{"app/app.jar", "app/sql/001.sql", "Project2App.exe", "app/web/main.js"} {
		if packageMethod(s) != zip.Deflate {
			t.Fatal(s)
		}
	}
	f, e := os.Create(filepath.Join(t.TempDir(), "a.exe"))
	if e != nil {
		t.Fatal(e)
	}
	w := zip.NewWriter(f)
	out, e := w.Create("page.js")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = out.Write([]byte(strings.Repeat("hello", 4096))); e != nil {
		t.Fatal(e)
	}
	if w.Close() != nil || f.Close() != nil || CompressionSavings(f.Name()) < 19000 {
		t.Fatal("missing savings")
	}
}
