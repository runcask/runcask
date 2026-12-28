package probe

import (
	"archive/zip"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"project2app/internal/build"
	"project2app/internal/detect"
	"project2app/internal/jvm"
	"strings"
	"testing"
	"time"
)

func checkPortableHTTP(t *testing.T, dir, body string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	hit := false
	err := Persistent(ctx, Config{Bundle: dir, JavaHome: jvm.Home(17, "")}, t.TempDir(), func(msg string) { t.Log(msg) }, func(addr string) {
		defer cancel()
		res, err := (&http.Client{Timeout: 6 * time.Second}).Get(addr + "/")
		if err != nil {
			t.Error(err)
			return
		}
		defer res.Body.Close()
		b, err := io.ReadAll(io.LimitReader(res.Body, 4096))
		hit = err == nil && res.StatusCode == 200 && strings.Contains(string(b), body)
	})
	if err != nil || !hit {
		t.Fatalf("HTTP response missing %q: %v", body, err)
	}
}

func TestExecutableWarHTTP(t *testing.T) {
	base := os.Getenv("P2A_SUITE")
	if base == "" {
		t.Skip("needs mini-java bundle")
	}
	// Reuse the sample's classes and stored nested libraries with Boot's real WarLauncher.
	src, err := zip.OpenReader(filepath.Join(base, "mini-java", "app.jar"))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	root := t.TempDir()
	file, err := os.Create(filepath.Join(root, "application.war"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	out := zip.NewWriter(file)
	mf, err := out.Create("META-INF/MANIFEST.MF")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.WriteString(mf, "Manifest-Version: 1.0\r\nMain-Class: org.springframework.boot.loader.launch.WarLauncher\r\nStart-Class: demo.Demo\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"WEB-INF/", "WEB-INF/classes/", "WEB-INF/lib/"} {
		if _, err = out.Create(name); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range src.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if !strings.HasPrefix(f.Name, "org/") && !strings.HasPrefix(f.Name, "BOOT-INF/classes/") && !strings.HasPrefix(f.Name, "BOOT-INF/lib/") {
			continue
		}
		item := *f
		item.Name = strings.Replace(item.Name, "BOOT-INF/", "WEB-INF/", 1)
		if err = out.Copy(&item); err != nil {
			t.Fatal(err)
		}
	}
	if err = out.Close(); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	if p := detect.Scan(root); !p.Ready() || p.Engine() != "spring" || p.Adapt.Jar != "application.war" {
		t.Fatal(p.Findings)
	}
	dst := filepath.Join(t.TempDir(), "war")
	if _, err = build.Run(t.Context(), root, dst, build.Options{Offline: true}); err != nil {
		t.Fatal(err)
	}
	checkPortableHTTP(t, dst, "Project2App")
}

func TestGradleLibraryHTTP(t *testing.T) {
	if os.Getenv("P2A_LAB") == "" {
		t.Skip("needs Gradle 8 and JDK 17")
	}
	root := t.TempDir()
	for name, data := range map[string]string{
		"settings.gradle":                 "rootProject.name='counter'\ninclude 'common'",
		"build.gradle":                    "plugins { id 'application' }\napplication { mainClass = 'Site' }\ndependencies { implementation project(':common') }",
		"common/build.gradle":             "plugins { id 'java-library' }",
		"common/src/main/java/Words.java": `public class Words { public static byte[] output(){return "library-ready".getBytes();} }`,
		"src/main/java/Site.java": `import com.sun.net.httpserver.HttpServer;
 import java.net.InetSocketAddress;
 public class Site {
 public static void main(String[] args) throws Exception{
 var s=HttpServer.create(new InetSocketAddress("127.0.0.1",Integer.getInteger("server.port")),0);
 var data=Words.output();
 s.createContext("/",e->{e.sendResponseHeaders(200,data.length);e.getResponseBody().write(data);e.close();});
 s.start();
 }}`,
	} {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	opt := build.Options{Offline: true}
	for i := 0; i < 2; i++ {
		dst := filepath.Join(t.TempDir(), "portable")
		r, err := build.Run(t.Context(), root, dst, opt)
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 && len(r.Reused) == 0 {
			t.Fatal("incremental build missed")
		}
		if _, err := os.Stat(filepath.Join(dst, "lib", "common.jar")); err != nil {
			libs, _ := filepath.Glob(filepath.Join(dst, "lib", "*"))
			t.Fatalf("pass %d libraries %v: %v", i, libs, err)
		}
		opt.Previous = dst
	}
	checkPortableHTTP(t, opt.Previous, "library-ready")
}
