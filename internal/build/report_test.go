package build

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"project2app/internal/detect"
	"strings"
	"testing"
)

func TestReportEscapesHTML(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"app.jar", "web/index.html", "sql/init.sql"} {
		put(t, filepath.Join(dir, f), "test")
	}
	files, e := inventory(dir)
	if e != nil {
		t.Fatal(e)
	}
	r := Report{Project: detect.Project{Version: detect.Version, Name: "<script>test</script>"}, BuiltUTC: "2026-12-18T00:00:00Z", Files: files}
	b, _ := json.Marshal(r)
	put(t, filepath.Join(dir, "manifest.json"), string(b))
	var out bytes.Buffer
	if e := HTML(&out, dir); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(out.String(), r.Project.Name) || !strings.Contains(out.String(), "&lt;script&gt;") {
		t.Fatal("unsafe HTML")
	}
	put(t, filepath.Join(dir, "app.jar"), "extra")
	if HTML(&out, dir) == nil {
		t.Fatal("tampered bundle must not receive a success report")
	}
}
