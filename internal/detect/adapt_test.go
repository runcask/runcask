package detect

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func projectFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for n, b := range files {
		f := filepath.Join(root, n)
		if e := os.MkdirAll(filepath.Dir(f), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(f, []byte(b), 0600); e != nil {
			t.Fatal(e)
		}
	}
	return root
}
func TestJavaAdapters(t *testing.T) {
	r := projectFixture(t, map[string]string{
		"server/build.gradle.kts":                          `plugins { id("org.springframework.boot") }; JavaLanguageVersion.of(17)`,
		"server/src/main/resources/application.properties": "spring.datasource.url=jdbc:mysql://localhost:3306/warehouse\nspring.data.redis.host=localhost",
		"ui/package.json":                                  `{"scripts":{"build":"vite build"}}`, "ui/package-lock.json": "{}", "ui/.env.production": "VITE_APP_BASE_API=/proxy",
	})
	p := Scan(r)
	if !p.Ready() || p.Adapt.Tool != "gradle" || p.Adapt.Frontend != "ui" || p.API != "/proxy" || p.Adapt.Strip || p.Database != "warehouse" || !p.Redis || p.Java != "17" {
		t.Fatal(p)
	}
	for _, o := range []Choices{{Cache: "off"}, {DB: "none"}, {Backend: "../bad"}, {Entry: "//bad"}, {API: "https://bad"}, {Database: "mysql"}} {
		if Inspect(r, o).Ready() {
			t.Fatal(o)
		}
	}
	r = projectFixture(t, map[string]string{"pom.xml": "<project><modules><module>a</module><module>b</module></modules></project>", "a/pom.xml": "<project/>", "b/pom.xml": "<project/>", "web/index.html": "hello"})
	if Scan(r).Ready() {
		t.Fatal("ambiguous entry")
	}
	p = Inspect(r, Choices{Module: "b", Prefix: "strip"})
	if !p.Ready() || p.Adapt.WebScript != "static" || p.Adapt.Module != "b" || !p.Adapt.Strip || p.Database != "" || p.Redis {
		t.Fatal(p)
	}
	r = projectFixture(t, map[string]string{"build.gradle": "sourceCompatibility = '21'"})
	if p := Scan(r); !p.Ready() || p.JVM() != 21 || Inspect(r, Choices{JVM: "17"}).Ready() {
		t.Fatal("expected Java 21")
	}
	r = projectFixture(t, map[string]string{"build.gradle": "sourceCompatibility = '22'"})
	if p := Scan(r); !p.Ready() || p.JVM() != 25 || Inspect(r, Choices{JVM: "21"}).Ready() {
		t.Fatal("requires Java 25")
	}
	r = projectFixture(t, map[string]string{"build.gradle": "sourceCompatibility = '26'"})
	if Scan(r).Ready() {
		t.Fatal("requires newer runtime")
	}
}
func TestOrderedImport(t *testing.T) {
	r := projectFixture(t, map[string]string{"pom.xml": "<project/>", "sql/init.sql": "CREATE DATABASE shop;\nSOURCE parts/schema.sql;\nINSERT INTO item VALUES (1);", "sql/parts/schema.sql": "CREATE TABLE item(id int);", "bad.sql": "SOURCE ../outside.sql;", "cycle.sql": "SOURCE cycle.sql;"})
	p := Scan(r)
	if !p.Ready() || p.Database != "shop" || strings.Join(p.Scripts, ",") != "init.sql,schema.sql,init.sql" {
		t.Fatal(p)
	}
	for _, o := range []Choices{{SQL: "bad.sql"}, {SQL: "cycle.sql"}, {SQL: "sql/init.sql\nsql/parts/schema.sql"}, {Database: "other"}, {DB: "none", SQL: "sql/init.sql"}} {
		if Inspect(r, o).Ready() {
			t.Fatal(o)
		}
	}
	files, e := ReadSQL(r, []string{filepath.Join(r, "sql/init.sql")})
	if e != nil || !strings.Contains(files[0].Text, "IF NOT EXISTS shop") {
		t.Fatal(e)
	}
}

func TestSuggestions(t *testing.T) {
	root := projectFixture(t, map[string]string{"a/pom.xml": "<project/>", "b/pom.xml": "<project/>", "web/index.html": "site"})
	p := Scan(root)
	if p.Ready() || len(p.Adapt.Candidates["Backend"]) != 2 {
		t.Fatal("missing candidates")
	}
	if !Inspect(root, Choices{Backend: "b"}).Ready() {
		t.Fatal("cannot resolve candidate")
	}
	if root := os.Getenv("P2A_TEST_C2C"); root != "" {
		p := Inspect(root, Choices{Framework: "spring", JVM: "17"})
		if p.Adapt != nil || !p.Ready() {
			t.Fatal("legacy seed order changed")
		}
		preview, _, e := PreviewSQL(root, Choices{Framework: "spring", JVM: "17"})
		if e != nil || preview.Database != "ry-vue" || len(preview.Steps) == 0 {
			t.Fatal("C2C preview", e)
		}
	}
}
func TestBootWarTask(t *testing.T) {
	for script, want := range map[string]bool{
		`plugins { id("org.springframework.boot"); id("war") }`:          true,
		"plugins { id 'org.springframework.boot' }\napply plugin: 'war'": true,
		"plugins {\n id(\"org.springframework.boot\")\n war\n}":          true,
		"plugins { id 'org.springframework.boot' } // id 'war'":          false,
	} {
		p := Scan(projectFixture(t, map[string]string{"build.gradle": script}))
		if !p.Ready() || p.Adapt.BootWar != want {
			t.Fatalf("%s: %v", script, p.Adapt)
		}
	}
}
func TestMavenJavaVersionIgnoresCommentsAndYaml(t *testing.T) {
	r := projectFixture(t, map[string]string{
		"pom.xml": `<project>
			<artifactId>demo</artifactId>
			<!-- <maven.compiler.release>21</maven.compiler.release> -->
			<!-- <java.version>25</java.version> -->
			<properties><java.version>17</java.version></properties>
		</project>`,
		"src/main/resources/application.yml": "note: '<release>25</release>'\n",
	})
	p := Scan(r)
	if !p.Ready() || p.JVM() != 17 || p.Java != "17" {
		t.Fatalf("expected Java 17, got jvm=%d java=%q ready=%v", p.JVM(), p.Java, p.Ready())
	}
}
func TestReviewableLabelDigitsAndHeaders(t *testing.T) {
	for _, ok := range []string{
		"密码（6-20位）",
		"请输入登录密码：",
		"Password (8-20 chars):",
		"X-CSRF-Token",
		"X-Custom-Auth-Token",
	} {
		if !ReviewableLabel(ok) {
			t.Fatalf("expected valid label %q", ok)
		}
	}
	for _, bad := range []string{
		"Admin123456",
		"sk-1234567890abcdef123456",
		"X-1234567890",
		"密码12345678",
		"secret_token_abcdef1234567890",
	} {
		if ReviewableLabel(bad) {
			t.Fatalf("expected rejected label %q", bad)
		}
	}
}
func TestUppercaseJarAndWarDetection(t *testing.T) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	m, _ := z.Create("META-INF/MANIFEST.MF")
	_, _ = m.Write([]byte("Main-Class: demo.Main\r\n"))
	c, _ := z.Create("demo/Main.class")
	_, _ = c.Write([]byte{0xca, 0xfe, 0xba, 0xbe, 0, 0, 0, 61})
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Shop.JAR", "WebApp.WAR"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		p := Scan(dir)
		if !p.Ready() || p.Adapt == nil || p.Adapt.Tool != "jar" || p.Adapt.Jar != name {
			t.Fatalf("auto-scan failed for %s: %+v", name, p.Findings)
		}
		p2 := Inspect(dir, Choices{Jar: name})
		if !p2.Ready() || p2.Adapt == nil || p2.Adapt.Jar != name {
			t.Fatalf("explicit Inspect failed for %s: %+v", name, p2.Findings)
		}
	}
}
