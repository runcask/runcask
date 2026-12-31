package build

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runcask/internal/detect"
	"runcask/internal/jvm"
	"slices"
	"strings"
	"testing"
)

// Resolve dependencies from the delivered tree, after the build workspace
// disappears. The fixture uses only local packages and no network registry.
func TestNodeManagersOffline(t *testing.T) {
	if os.Getenv("P2A_WEB_QA") == "" {
		t.Skip("requires npm, pnpm and Yarn")
	}
	for _, mgr := range []string{"npm", "pnpm", "yarn"} {
		t.Run(mgr, func(t *testing.T) {
			root := t.TempDir()
			put(t, filepath.Join(root, "package.json"), `{"name":"runcask-fixture","version":"1.0.0","private":true,"scripts":{"start":"node ./server.js"},"dependencies":{"upper":"file:./vendor/upper"}}`)
			put(t, filepath.Join(root, "server.js"), "console.log(require('upper'))\n")
			put(t, filepath.Join(root, "vendor/upper/package.json"), `{"name":"upper","version":"1.0.0","main":"dist/index.js","dependencies":{"lower":"file:../lower"}}`)
			put(t, filepath.Join(root, "vendor/upper/dist/index.js"), "module.exports=require('lower')+'-upper'\n")
			put(t, filepath.Join(root, "vendor/lower/package.json"), `{"name":"lower","version":"1.0.0","main":"build/index.js"}`)
			put(t, filepath.Join(root, "vendor/lower/build/index.js"), "module.exports='lower'\n")
			args := []string{"install", "--offline"}
			if mgr == "yarn" {
				version, err := exec.CommandContext(t.Context(), "yarn", "--version").Output()
				if err != nil {
					t.Fatal(err)
				}
				if !strings.HasPrefix(string(version), "1.") {
					put(t, filepath.Join(root, ".yarnrc.yml"), "enableNetwork: false\n")
					put(t, filepath.Join(root, "yarn.lock"), "")
					args = []string{"install", "--no-immutable"}
				}
			}
			cmd := exec.CommandContext(t.Context(), mgr, args...)
			cmd.Dir = root
			if b, e := cmd.CombinedOutput(); e != nil {
				t.Fatalf("creating local lockfile: %v %s", e, b)
			}
			out := filepath.Join(t.TempDir(), "bundle")
			if _, err := Run(t.Context(), root, out, Options{Offline: true}); err != nil {
				t.Fatal(err)
			}
			if err := Verify(out); err != nil {
				t.Fatal(err)
			}
			cmd = exec.CommandContext(t.Context(), jvm.FindNode(), "server.js")
			cmd.Dir = filepath.Join(out, "node-app")
			cmd.Env = append(os.Environ(), "NODE_PATH=")
			if b, e := cmd.CombinedOutput(); e != nil || strings.TrimSpace(string(b)) != "lower-upper" {
				t.Fatalf("running delivered package: %v %.230s", e, b)
			}
		})
	}
}

func TestNodePruneMustSucceedOffline(t *testing.T) {
	if jvm.FindNode() == "" {
		t.Skip("requires Node.js")
	}
	root := t.TempDir()
	put(t, filepath.Join(root, "package.json"), `{"devDependencies":{"example":"1.0.0"}}`)
	put(t, filepath.Join(root, "server.js"), "console.log('ok')")
	p := detect.Inspect(root, detect.Choices{})
	want := errors.New("prune interrupted")
	var prune []string
	err := buildNodeBundle(t.Context(), root, t.TempDir(), &Report{}, p, Options{Offline: true}, func(_ string, args []string, _ string) error {
		if slices.Contains(args, "prune") {
			prune = args
			return want
		}
		return nil
	})
	if !errors.Is(err, want) || !slices.Contains(prune, "--offline") {
		t.Fatalf("prune failed silently or ignored offline mode, args=%v err=%v", prune, err)
	}
}

func TestLocalDependencyUsesDeliveredTree(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	put(t, filepath.Join(root, "package-lock.json"), `{"packages":{"node_modules/helper":{"link":true,"resolved":"vendor/helper"}}}`)
	put(t, filepath.Join(root, "vendor/helper/package.json"), "{}")
	put(t, filepath.Join(root, "vendor/helper/shop.db"), "fixture")
	put(t, filepath.Join(root, "vendor/helper/dist/lib.js"), "module.exports = true")
	if err := os.Mkdir(filepath.Join(root, "node_modules"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "vendor/helper"), filepath.Join(root, "node_modules/helper")); err != nil {
		t.Skip("symlinks unavailable")
	}
	if err := copyNodeTree(t.Context(), root, out, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "node_modules/helper/dist/lib.js")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "node_modules/helper/shop.db")); !os.IsNotExist(err) {
		t.Fatal("copied unsanitized vendor state")
	}
}

func TestNodeOptionalAndShrinkwrap(t *testing.T) {
	if os.Getenv("P2A_WEB_QA") == "" || jvm.FindNode() == "" {
		t.Skip("requires npm and Node.js")
	}
	for _, tc := range []struct{ name, field string }{
		{"optional", "optionalDependencies"}, {"shrinkwrap", "dependencies"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			put(t, filepath.Join(root, "package.json"), `{"name":"rc-test","version":"1.0.0","private":true,"`+tc.field+`":{"helper":"file:./lib/helper"}}`)
			put(t, filepath.Join(root, "lib/helper/package.json"), `{"name":"helper","version":"1.0.0","main":"index.js"}`)
			put(t, filepath.Join(root, "lib/helper/index.js"), "module.exports='installed'")
			put(t, filepath.Join(root, "server.js"), "console.log(require('helper'))")
			install := exec.CommandContext(t.Context(), jvm.ResolveTool("npm"), "install", "--offline", "--no-audit", "--no-fund")
			install.Dir = root
			if b, err := install.CombinedOutput(); err != nil {
				t.Fatalf("lockfile: %v %.250s", err, b)
			}
			if tc.name == "shrinkwrap" {
				if err := os.Rename(filepath.Join(root, "package-lock.json"), filepath.Join(root, "npm-shrinkwrap.json")); err != nil {
					t.Fatal(err)
				}
			}
			out := filepath.Join(t.TempDir(), "app")
			r, err := Run(t.Context(), root, out, Options{Offline: true})
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Steps) == 0 || !strings.HasPrefix(r.Steps[0].Command, "npm ci ") {
				t.Errorf("missed locked install: %v", r.Steps)
			}
			cmd := exec.CommandContext(t.Context(), jvm.FindNode(), "server.js")
			cmd.Dir = filepath.Join(out, "node-app")
			cmd.Env = append(os.Environ(), "NODE_PATH=")
			if b, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(b)) != "installed" {
				t.Fatalf("missing runtime dependency: %v %.180s", err, b)
			}
		})
	}
}

func TestNextRequiresProductionBuild(t *testing.T) {
	src := t.TempDir()
	put(t, filepath.Join(src, "package.json"), `{"dependencies":{"next":"16.1.6"},"scripts":{"start":"next start"}}`)
	if p := detect.Inspect(src, detect.Choices{}); p.Ready() {
		t.Error("next start without build was accepted")
	}
	put(t, filepath.Join(src, "package.json"), `{"dependencies":{"next":"16.1.6"},"scripts":{"build":"node build.js","start":"next start"}}`)
	p := detect.Inspect(src, detect.Choices{})
	if !p.Ready() || p.Engine() != "nextjs" {
		t.Fatal(p.Findings)
	}
	dst := t.TempDir()
	put(t, filepath.Join(dst, "node-app", p.Adapt.StartFile), "fixture")
	if err := checkPolyglotBundle(dst, p); err == nil {
		t.Error("packaged next start without .next/BUILD_ID")
	}
	put(t, filepath.Join(dst, "node-app", "node_modules", "helper", ".next", "BUILD_ID"), "ignored")
	put(t, filepath.Join(dst, "node-app", "node_modules", "helper", ".next", "routes-manifest.json"), "{}")
	put(t, filepath.Join(dst, "node-app", ".next", "BUILD_ID"), "")
	if err := checkPolyglotBundle(dst, p); err == nil {
		t.Error("empty production build or a dependency was accepted")
	}
	put(t, filepath.Join(dst, "node-app", ".next", "BUILD_ID"), "app")
	if err := checkPolyglotBundle(dst, p); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dst, "node-app", ".next", "BUILD_ID")); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(dst, "node-app", "build", "app", "BUILD_ID"), "app")
	put(t, filepath.Join(dst, "node-app", "build", "app", "routes-manifest.json"), "{}")
	if err := checkPolyglotBundle(dst, p); err != nil {
		t.Fatal(err)
	}
}

// Install a root server that uses a scoped workspace and a second local package.
// Exercise the delivered tree after the staging copy has already disappeared.
func TestNodeWorkspacesOffline(t *testing.T) {
	if os.Getenv("P2A_WEB_QA") == "" || jvm.FindNode() == "" {
		t.Skip("requires Node.js, npm, pnpm and Yarn")
	}
	for _, mgr := range []string{"npm", "pnpm", "yarn"} {
		t.Run(mgr, func(t *testing.T) {
			root := t.TempDir()
			args := []string{"install", "--offline"}
			version := "1.0.0"
			pkg := map[string]any{"name": "rc-root", "version": "1.0.0", "private": true, "workspaces": []string{"packages/*"}}
			switch mgr {
			case "pnpm":
				put(t, filepath.Join(root, "pnpm-workspace.yaml"), "packages:\n  - 'packages/*'\n")
				delete(pkg, "workspaces")
				version = "workspace:*"
			case "yarn":
				v, err := exec.CommandContext(t.Context(), mgr, "--version").Output()
				if err != nil {
					t.Fatal(err)
				}
				if !strings.HasPrefix(string(v), "1.") {
					put(t, filepath.Join(root, ".yarnrc.yml"), "enableNetwork: false\nnodeLinker: node-modules\n")
					put(t, filepath.Join(root, "yarn.lock"), "")
					args = []string{"install", "--no-immutable"}
					version = "workspace:*"
				}
			}
			// npm workspaces are installed even without root dependencies.
			if mgr != "npm" {
				pkg["dependencies"] = map[string]string{"@rc/upper": version}
			}
			config, err := json.Marshal(pkg)
			if err != nil {
				t.Fatal(err)
			}
			put(t, filepath.Join(root, "package.json"), string(config))
			put(t, filepath.Join(root, "server.js"), `const http = require('node:http')
const value = require('@rc/upper')
const server = http.createServer((req, res) => res.end(value))
setTimeout(() => process.exit(2), 10000).unref()
server.listen(0, '127.0.0.1', () => {
  http.get({host:'127.0.0.1',port:server.address().port,agent:false}, res => {
    res.pipe(process.stdout)
    res.on('end', () => server.close())
  })
})`)
			put(t, filepath.Join(root, "packages/upper/package.json"), `{"name":"@rc/upper","version":"1.0.0","main":"dist/index.js","dependencies":{"lower":"`+version+`"}}`)
			put(t, filepath.Join(root, "packages/upper/dist/index.js"), "module.exports=require('lower')+'-upper'")
			put(t, filepath.Join(root, "packages/upper/tmp.sqlite"), "fixture only")
			put(t, filepath.Join(root, "packages/lower/package.json"), `{"name":"lower","version":"1.0.0"}`)
			put(t, filepath.Join(root, "packages/lower/index.js"), "module.exports='lower'")
			cmd := exec.CommandContext(t.Context(), mgr, args...)
			cmd.Dir = root
			if b, e := cmd.CombinedOutput(); e != nil {
				t.Fatalf("lockfile: %v %.350s", e, b)
			}
			out := filepath.Join(t.TempDir(), "app")
			if _, err := Run(t.Context(), root, out, Options{Offline: true}); err != nil {
				t.Fatal(err)
			}
			if err := Verify(out); err != nil {
				t.Fatal(err)
			}
			cmd = exec.CommandContext(t.Context(), jvm.FindNode(), "server.js")
			cmd.Dir = filepath.Join(out, "node-app")
			cmd.Env = append(os.Environ(), "NODE_PATH=")
			if b, e := cmd.CombinedOutput(); e != nil || strings.TrimSpace(string(b)) != "lower-upper" {
				t.Fatalf("delivered workspace: %v %.250s", e, b)
			}
			if err := filepath.WalkDir(out, func(path string, d os.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				if d.Type()&os.ModeSymlink != 0 || d.Name() == "tmp.sqlite" {
					t.Error("link or local state in workspace", path)
					return nil
				}
				switch d.Name() {
				case ".modules.yaml", ".pnpm-workspace-state-v1.json", ".package-lock.json", ".yarn-state.yml":
					t.Error("manager state in application:", d.Name())
				}
				raw, e := os.ReadFile(path)
				if e != nil {
					return e
				}
				for _, dir := range []string{root, os.TempDir(), os.Getenv("HOME")} {
					if len(dir) > 3 && (strings.Contains(string(raw), dir) || strings.Contains(string(raw), filepath.ToSlash(dir))) {
						t.Errorf("local path in %s", d.Name())
						break
					}
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestNodeWorkspaceLimits(t *testing.T) {
	for _, test := range []string{"outside", "cycle", "stale-lock", "missing-package", "frontend", "broken"} {
		t.Run(test, func(t *testing.T) {
			back, app := t.TempDir(), t.TempDir()
			target := filepath.Join(back, "packages/child")
			if test == "outside" {
				target = t.TempDir()
			}
			if test != "broken" {
				put(t, filepath.Join(target, "index.js"), "fixture")
			}
			if test != "missing-package" && test != "broken" {
				put(t, filepath.Join(target, "package.json"), "{}")
			}
			link := func(from, to string) {
				if err := os.MkdirAll(filepath.Dir(to), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(from, to); err != nil {
					t.Skip("symlink unavailable")
				}
			}
			link(target, filepath.Join(back, "node_modules/child"))
			exclude := ""
			switch test {
			case "cycle":
				link(target, filepath.Join(target, "node_modules/child"))
			case "stale-lock":
				put(t, filepath.Join(back, "package-lock.json"), `{"packages":{"node_modules/child":{"link":true,"resolved":"other"}}}`)
			case "frontend":
				exclude = "packages/child"
			}
			if e := copyNodeTree(t.Context(), back, app, exclude); e == nil || !strings.Contains(e.Error(), "node_modules") {
				t.Fatalf("invalid workspace: %v", e)
			}
			if _, e := os.Lstat(filepath.Join(app, "node_modules/child")); !os.IsNotExist(e) {
				t.Fatal("workspace copied despite failed validation")
			}
		})
	}
}
