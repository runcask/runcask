package probe_test

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"runcask/internal/audit"
	"runcask/internal/build"
	"runcask/internal/detect"
	"runcask/internal/jvm"
	"runcask/internal/probe"
	"strings"
	"testing"
	"time"
)

func httpGetBody(t *testing.T, url string) (int, string) {
	t.Helper()
	cli := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := cli.Get(url)
	if err != nil {
		t.Fatalf("GET %s failed: %v", url, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s failed: %v", url, err)
	}
	return resp.StatusCode, string(b)
}

func TestPythonSQLiteEndToEnd(t *testing.T) {
	if jvm.FindPython() == "" {
		t.Skip("python3 not installed")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	exampleDir := filepath.Join(repoRoot, "examples", "python-http")
	choices := detect.Choices{DB: "sqlite", SQL: "seeds/visits.sql", Health: "/health"}

	// 1. Preview + native SQLite TrialEmbedded (zero Java / JDBC required)
	prev, files, err := detect.PreviewSQL(exampleDir, choices)
	if err != nil {
		t.Fatalf("PreviewSQL failed: %v", err)
	}
	if prev.Tool != "python" || prev.DBKind != "sqlite" {
		t.Fatalf("unexpected preview: %+v", prev)
	}
	tables, err := probe.TrialEmbedded(context.Background(), probe.Config{}, prev, files)
	if err != nil {
		t.Fatalf("TrialEmbedded native sqlite failed: %v", err)
	}
	if len(tables) != 1 || tables[0] != "visits" {
		t.Fatalf("expected [visits] table, got %v", tables)
	}

	// 2. Build clean bundle & audit
	bundle := filepath.Join(t.TempDir(), "py-bundle")
	rep, err := build.Run(context.Background(), exampleDir, bundle, build.Options{Choices: choices, Offline: true})
	if err != nil {
		t.Fatalf("build.Run python-http failed: %v", err)
	}
	if rep.StartClass != "server.py" {
		t.Fatalf("expected StartClass server.py, got %q", rep.StartClass)
	}
	if err := build.CheckSettings(bundle); err != nil {
		t.Fatalf("CheckSettings failed: %v", err)
	}
	if err := probe.ValidateBundle(bundle); err != nil {
		t.Fatalf("ValidateBundle failed: %v", err)
	}
	risk, err := audit.Scan(context.Background(), bundle, false)
	if err != nil || risk.Check() != nil {
		t.Fatalf("audit failed: err=%v check=%v findings=%+v", err, risk.Check(), risk.Findings)
	}

	// 3. Launch live Python service behind Runcask reverse proxy WITHOUT JavaHome and verify persistence across restarts
	dataRoot := filepath.Join(t.TempDir(), "py-data")
	runOnce := func(wantCount string) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		readyCh := make(chan string, 1)
		errCh := make(chan error, 1)
		go func() {
			errCh <- probe.Persistent(ctx, probe.Config{Bundle: bundle}, dataRoot, func(stage string) {
				t.Logf("stage: %s", stage)
			}, func(origin string) {
				readyCh <- origin
			})
		}()
		select {
		case err := <-errCh:
			t.Fatalf("Persistent exited early: %v", err)
		case origin := <-readyCh:
			code, health := httpGetBody(t, origin+"/health")
			if code != 200 || !strings.Contains(health, `"python"`) {
				t.Fatalf("unexpected /health: code=%d body=%s", code, health)
			}
			code, body := httpGetBody(t, origin+"/")
			if code != 200 || !strings.Contains(body, "<strong>"+wantCount+"</strong>") {
				t.Fatalf("expected visit count %s, got code=%d body=%s", wantCount, code, body)
			}
			cancel()
			if err := <-errCh; err != nil && err != context.Canceled {
				t.Fatalf("Persistent shutdown error: %v", err)
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for Python server")
		}
	}
	// Seed inserted 1 row -> first GET inserts row #2; restart + second GET inserts row #3!
	runOnce("2")
	runOnce("3")
}

func TestNodeHTTPEndToEnd(t *testing.T) {
	if jvm.FindNode() == "" {
		t.Skip("node not installed")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	exampleDir := filepath.Join(repoRoot, "examples", "node-http")
	choices := detect.Choices{DB: "none", Health: "/health"}

	bundle := filepath.Join(t.TempDir(), "node-bundle")
	rep, err := build.Run(context.Background(), exampleDir, bundle, build.Options{Choices: choices, Offline: true})
	if err != nil {
		t.Fatalf("build.Run node-http failed: %v", err)
	}
	if rep.StartClass != "server.js" {
		t.Fatalf("expected StartClass server.js, got %q", rep.StartClass)
	}
	if err := build.CheckSettings(bundle); err != nil {
		t.Fatalf("CheckSettings failed: %v", err)
	}
	if err := probe.ValidateBundle(bundle); err != nil {
		t.Fatalf("ValidateBundle failed: %v", err)
	}
	risk, err := audit.Scan(context.Background(), bundle, false)
	if err != nil || risk.Check() != nil {
		t.Fatalf("audit failed: err=%v check=%v", err, risk.Check())
	}

	dataRoot := filepath.Join(t.TempDir(), "node-data")
	runOnce := func(wantCount string) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		readyCh := make(chan string, 1)
		errCh := make(chan error, 1)
		go func() {
			errCh <- probe.Persistent(ctx, probe.Config{Bundle: bundle}, dataRoot, func(stage string) {
				t.Logf("stage: %s", stage)
			}, func(origin string) {
				readyCh <- origin
			})
		}()
		select {
		case err := <-errCh:
			t.Fatalf("Persistent exited early: %v", err)
		case origin := <-readyCh:
			code, health := httpGetBody(t, origin+"/health")
			if code != 200 || !strings.Contains(health, `"node"`) {
				t.Fatalf("unexpected /health: code=%d body=%s", code, health)
			}
			code, body := httpGetBody(t, origin+"/")
			if code != 200 || !strings.Contains(body, "<strong>"+wantCount+"</strong>") {
				t.Fatalf("expected visit count %s, got code=%d body=%s", wantCount, code, body)
			}
			cancel()
			if err := <-errCh; err != nil && err != context.Canceled {
				t.Fatalf("Persistent shutdown error: %v", err)
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for Node server")
		}
	}
	runOnce("1")
	runOnce("2")
}
