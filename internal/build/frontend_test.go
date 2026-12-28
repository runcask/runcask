package build

import (
	"os"
	"os/exec"
	"path/filepath"
	"project2app/internal/detect"
	"testing"
)

func TestFrontendManagersOffline(t *testing.T) {
	suite := os.Getenv("P2A_SUITE")
	if suite == "" || os.Getenv("P2A_WEB_QA") == "" {
		t.Skip("requires sample Java 8 JAR and local npm, pnpm, yarn")
	}
	for _, manager := range []string{"npm", "pnpm", "yarn"} {
		t.Run(manager, func(t *testing.T) {
			d := t.TempDir()
			root := filepath.Join(d, "src")
			web := filepath.Join(root, "ui")
			if e := os.CopyFS(root, os.DirFS(filepath.Join(suite, "http8"))); e != nil {
				t.Fatal(e)
			}
			folder := "dist/project/browser"
			custom := ""
			if manager == "pnpm" {
				folder = "result/pages"
				put(t, filepath.Join(web, "vite.config.ts"), "export default {build:{outDir:'result/pages'}}")
			}
			if manager == "yarn" {
				folder = "public/site"
				custom = folder
			}
			put(t, filepath.Join(web, "package.json"), `{"private":true,"name":"web-build-test","version":"1.0.0","scripts":{"build":"node run.cjs"}}`)
			put(t, filepath.Join(web, "run.cjs"), "const fs=require('fs'); fs.mkdirSync('"+folder+"',{recursive:true}); fs.writeFileSync('"+folder+"/index.html','"+manager+"');")
			cmd := exec.CommandContext(t.Context(), manager, "install", "--offline")
			cmd.Dir = web
			if b, e := cmd.CombinedOutput(); e != nil {
				t.Fatalf("lock: %v %s", e, b)
			}
			opts := Options{Choices: detect.Choices{Jar: "app.jar", Frontend: "ui", JVM: "8", WebDir: custom, Heap: "640", Routes: "/files,/ws", Health: "/ready"}, Offline: true}
			out := filepath.Join(d, "result")
			report, e := Run(t.Context(), root, out, opts)
			if e != nil {
				t.Fatal(e)
			}
			a := report.Project.Adapt
			b, e := os.ReadFile(filepath.Join(out, "web", "index.html"))
			if e != nil || string(b) != manager || a.Manager() != manager || a.HeapMB != 640 || len(a.Routes) != 2 || a.Health != "/ready" {
				t.Fatal("incorrect frontend", e, a)
			}
			if e = Verify(out); e != nil {
				t.Fatal(e)
			}
		})
	}
}
