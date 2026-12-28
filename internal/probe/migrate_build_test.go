package probe

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"project2app/internal/build"
	"project2app/internal/detect"
	"testing"
	"time"
)

// Use the ordinary build path so the test includes script resolution,
// packing order, the stored schema receipt and the real Java application.
func TestUpgradeFromSource(t *testing.T) {
	if os.Getenv("P2A_MIGRATION_QA") == "" {
		t.Skip("requires cached Gradle, H2 and JDK 17")
	}
	d := t.TempDir()
	src := filepath.Join(d, "source")
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(os.CopyFS(src, os.DirFS("../../examples/gradle-shop")))
	opts := build.Options{Offline: true, Choices: detect.Choices{DB: "h2", SQL: "seeds/visits.sql", JVM: "17", Heap: "512"}}
	first, second, root := filepath.Join(d, "first"), filepath.Join(d, "second"), filepath.Join(d, "installed")
	_, e := build.Run(t.Context(), src, first, opts)
	must(e)
	visit := func(bundle string, count int) {
		t.Helper()
		ctx, stop := context.WithTimeout(t.Context(), 60*time.Second)
		defer stop()
		got := ""
		err := Persistent(ctx, Config{Bundle: bundle, JavaHome: os.Getenv("P2A_JAVA")}, root, func(string) {}, func(addr string) {
			defer stop()
			res, e := (&http.Client{Timeout: 5 * time.Second}).Post(addr+"/visit", "text/plain", nil)
			if e != nil {
				t.Error(e)
				return
			}
			defer res.Body.Close()
			b, e := io.ReadAll(res.Body)
			if e != nil {
				t.Error(e)
			}
			got = string(b)
		})
		must(err)
		if got != fmt.Sprintf("visits=%d", count) {
			t.Fatalf("counter got %q; want %d", got, count)
		}
	}
	visit(first, 1)
	must(os.Mkdir(filepath.Join(src, "migrations"), 0700))
	const extra = "migrations/V2__visits.sql"
	must(os.WriteFile(filepath.Join(src, extra), []byte("ALTER TABLE visits ADD COLUMN note VARCHAR(40); UPDATE visits SET total=total+10;"), 0600))
	opts.Choices.SQL += "\n" + extra
	opts.Previous = first
	_, e = build.Run(t.Context(), src, second, opts)
	must(e)
	must(BeforeUpgrade(root, second))
	visit(second, 12)
	visit(second, 13)
	if BeforeUpgrade(root, first) == nil {
		t.Fatal("allowed incompatible downgrade")
	}
}
