package probe

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"project2app/internal/build"
	"project2app/internal/detect"
	"strings"
	"testing"
	"time"
)

func TestSuiteHTTP(t *testing.T) {
	root := os.Getenv("P2A_SUITE")
	if root == "" {
		t.Skip("local sample bundles required")
	}
	for _, c := range []struct {
		folder, engine, body string
		version              int
	}{
		{"http8", "http", "HTTP | Java 1.8", 8}, {"micronaut17-json", "micronaut", "Micronaut | Java 17", 17}, {"quarkus21", "quarkus", "Quarkus | Java 21", 21}, {"mini-java", "spring", "Project2App", 17},
	} {
		t.Run(c.folder, func(t *testing.T) {
			cfg := Config{Bundle: filepath.Join(root, c.folder), JavaHome: os.Getenv("P2A_JAVA")}
			plan, e := build.ProjectAt(cfg.Bundle)
			if e != nil || plan.JVM() != c.version || plan.Engine() != c.engine {
				t.Fatalf("plan %v %v", plan, e)
			}
			if e := build.CheckSettings(cfg.Bundle); e != nil {
				t.Fatal(e)
			}
			ctx, stop := context.WithTimeout(context.Background(), 50*time.Second)
			defer stop()
			hit := false
			err := Persistent(ctx, cfg, t.TempDir(), func(s string) { t.Log(s) }, func(addr string) {
				defer stop()
				res, e := (&http.Client{Timeout: 6 * time.Second}).Get(addr + "/")
				if e != nil {
					t.Error(e)
					return
				}
				defer res.Body.Close()
				b, e := io.ReadAll(io.LimitReader(res.Body, 4096))
				if e != nil || res.StatusCode != 200 || !strings.Contains(string(b), c.body) {
					t.Errorf("HTTP %d, expected %s", res.StatusCode, c.body)
					return
				}
				hit = true
				t.Log(string(b))
			})
			if err != nil || !hit {
				t.Fatalf("launch %v", err)
			}
		})
	}
}
func TestSuiteSQL(t *testing.T) {
	root := os.Getenv("P2A_SUITE")
	if root == "" {
		t.Skip("example and MySQL required")
	}
	plan, files, e := detect.PreviewSQL(filepath.Join(root, "../examples/mini-java"), detect.Choices{DB: "mysql", Database: "sample_db", SQL: "seeds/01.sql\nseeds/02.sql"})
	if e != nil || len(plan.Steps) != 2 || plan.Steps[0].Creates != 1 || plan.Steps[1].Inserts != 1 {
		t.Fatalf("preview %v %v", plan, e)
	}
	cfg := Config{MySQLHome: os.Getenv("P2A_MYSQL")}
	tables, e := TrialSQL(context.Background(), cfg, plan.Database, files)
	if e != nil || len(tables) != 1 || tables[0] != "demo_item" {
		t.Fatalf("tables %v err %v", tables, e)
	}
	files[0], files[1] = files[1], files[0]
	_, e = TrialSQL(context.Background(), cfg, plan.Database, files)
	if e == nil || !strings.Contains(e.Error(), "02.sql") {
		t.Fatalf("missing order error %v", e)
	}
	t.Log(e)
}
