package audit

import (
	"archive/zip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResources(t *testing.T) {
	root := t.TempDir()
	marker := "synthetic" + "-fixture"
	f, e := os.Create(filepath.Join(root, "app.jar"))
	if e != nil {
		t.Fatal(e)
	}
	w := zip.NewWriter(f)
	entry, e := w.Create("BOOT-INF/classes/application.yml")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = entry.Write([]byte("password: ${DB_PASSWORD}\napi_key: " + marker + "\n")); e != nil {
		t.Fatal(e)
	}
	if e = errors.Join(w.Close(), f.Close()); e != nil {
		t.Fatal(e)
	}
	for name, data := range map[string]string{"main.js": "const apiKey = '" + marker + "'", "init.sql": "SET password = '" + marker + "';", "server.properties": "spring.profiles.active=prod\ndb.url=jdbc:mysql://db.internal/demo", "safe.yaml": "password: ${PASSWORD:}\nsecret: ''\nurl: jdbc:mysql://localhost/app"} {
		if e = os.WriteFile(filepath.Join(root, name), []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
	}
	r, e := Scan(context.Background(), root, false)
	if e != nil || r.Blocked != 5 || r.Check() == nil || strings.Contains(r.Check().Error(), marker) {
		t.Fatalf("audit %v %+v", e, r)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = Scan(ctx, root, false); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}
func TestDemoAudit(t *testing.T) {
	root := os.Getenv("P2A_AUDIT_TEST")
	if root == "" {
		t.Skip("optional bundle")
	}
	r, e := Scan(context.Background(), root, false)
	if e != nil || r.Blocked > 0 {
		t.Fatalf("audit %v count %d, %v", e, r.Blocked, r.Check())
	}
	t.Log("checked", r.Scanned)
}

func TestFormattingLiterals(t *testing.T) {
	var r Report
	ctx := context.Background()
	if e := r.text(ctx, "client.js", []byte("const header='-----BEGIN PRIVATE KEY-----'")); e != nil {
		t.Fatal(e)
	}
	if e := r.text(ctx, "app.jar!/org/eclipse/parsson/messages.properties", []byte("parser.invalid.token=Invalid token={0} near {1}. Expected token: {2}")); e != nil {
		t.Fatal(e)
	}
	if r.Blocked != 0 || r.Warnings != 1 {
		t.Fatal(r)
	}
	if e := r.text(ctx, "key.pem", []byte("-----BEGIN PRIVATE KEY-----\n")); e != nil || r.Blocked != 1 {
		t.Fatal(r)
	}
}

func TestMoreFormats(t *testing.T) {
	var r Report
	for path, body := range map[string]string{
		"db.xml":          "<password>example</password>",
		"init.sql":        "CREATE USER 'example' IDENTIFIED BY 'example';",
		"application.xml": "<secret>${APP_SECRET}</secret>",
		"web.js":          "const password='a!';",
	} {
		if err := r.text(context.Background(), path, []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if r.Blocked != 3 {
		t.Fatal(r)
	}
}
func TestScanInsideSrcLogsAndTarget(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(p, []byte(body), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write("backend/src/main/java/com/acme/logs/Auth.java", `String password = "synthetic-secret-value";`)
	write("frontend/src/views/target/api.js", `const secret = "synthetic-secret-value";`)
	write("backend/target/generated.js", `const secret = "synthetic-secret-value";`)
	write("backend/logs/runtime.js", `const secret = "synthetic-secret-value";`)
	r, e := Scan(context.Background(), root, true)
	if e != nil || r.Blocked != 2 {
		t.Fatalf("expected 2 blocked findings inside src subdirs, got %+v (err=%v)", r, e)
	}
}
