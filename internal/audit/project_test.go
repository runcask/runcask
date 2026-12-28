package audit

import (
	"os"
	"path/filepath"
	"project2app/internal/build"
	"project2app/internal/detect"
	"strings"
	"testing"
)

func TestApprovalSurvivesBuild(t *testing.T) {
	suite := os.Getenv("P2A_SUITE")
	if suite == "" {
		t.Skip("requires sample jar")
	}
	d := t.TempDir()
	src := filepath.Join(d, "source")
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(os.CopyFS(src, os.DirFS(filepath.Join(suite, "http8"))))
	must(os.Mkdir(filepath.Join(src, "web"), 0700))
	must(os.WriteFile(filepath.Join(src, "web/index.html"), []byte("test"), 0600))
	label := "请重新核对您的通行口令"
	must(os.WriteFile(filepath.Join(src, "web/ui.json"), []byte(`{"password":"`+label+`"}`), 0600))
	for _, row := range []struct {
		label, name string
		blocked     bool
	}{{label, "allowed", false}, {"", "different", true}} {
		out := filepath.Join(d, row.name)
		_, e := build.Run(t.Context(), src, out, build.Options{Choices: detect.Choices{Jar: "app.jar", JVM: "8", Frontend: "web", UILabels: row.label}, Offline: true})
		must(e)
		data, e := os.ReadFile(filepath.Join(out, "manifest.json"))
		must(e)
		if strings.Contains(string(data), label) {
			t.Fatal("plain approval leaked into manifest")
		}
		r, e := Scan(t.Context(), out, false)
		must(e)
		if (r.Blocked > 0) != row.blocked || len(r.Findings) == 0 {
			t.Fatal(row.name, r)
		}
	}
}
