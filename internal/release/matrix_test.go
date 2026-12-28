package release

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"project2app/internal/build"
	"project2app/internal/probe"
	"strconv"
	"testing"
	"time"
)

// P2A_MATRIX supplies unpackaged builds for development. P2A_INSTALL_MATRIX exercises actual installers.
func TestExternalProjects(t *testing.T) {
	base, packages := os.Getenv("P2A_MATRIX"), os.Getenv("P2A_INSTALL_MATRIX")
	if base == "" && packages == "" {
		t.Skip("requires trusted matrix fixtures")
	}
	for _, name := range []string{"Rest", "MVC", "Forms", "Data", "WebSocket", "Uploads", "Actuator", "Qute", "Fruits", "Async", "http8", "micronaut17"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := filepath.Join(t.TempDir(), "临时 项目")
			bundle := filepath.Join(base, name)
			if packages != "" {
				setup := filepath.Join(packages, name+"-Setup.exe")
				if err := Install(setup, root); err != nil {
					t.Fatal(err)
				}
				bundle = filepath.Join(root, "program", "app")
			}
			p, err := build.ProjectAt(bundle)
			if err != nil {
				t.Fatal(err)
			}
			if name == "Rest" && p.Adapt.Entry != "/greeting" {
				t.Fatal("wrong opening page")
			}
			if name == "Data" && p.DBKind != "h2" {
				t.Fatal("H2 missing")
			}
			rounds := 1
			if name == "Data" {
				rounds = 2
			}
			for n := 0; n < rounds; n++ {
				ctx, stop := context.WithTimeout(t.Context(), 65*time.Second)
				ran := false
				err = probe.Persistent(ctx, probe.Config{Bundle: bundle, JavaHome: os.Getenv("P2A_JAVA")}, root, func(s string) { t.Log(s) }, func(url string) {
					defer stop()
					ran = true
					// Allow a separate timeout for the client so failure cannot hang the app.
					client, cancel := context.WithTimeout(ctx, 18*time.Second)
					defer cancel()
					if b, e := exec.CommandContext(client, "node", "../../tools/project-smoke.mjs", name, url, strconv.Itoa(n)).CombinedOutput(); e != nil {
						t.Errorf("request check %v: %.650s", e, b)
					}
				})
				stop()
				if err != nil || !ran {
					t.Fatalf("startup failed %v", err)
				}
				if t.Failed() {
					return
				}
			}
		})
	}
}
