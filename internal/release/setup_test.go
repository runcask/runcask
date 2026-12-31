package release

import (
	"archive/zip"
	"os"
	"path/filepath"
	"runcask/internal/probe"
	"testing"
)

func TestRejectTraversal(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "bad.exe")
	f, e := os.Create(src)
	if e != nil {
		t.Fatal(e)
	}
	z := zip.NewWriter(f)
	w, e := z.Create("app/../../extra")
	if e != nil {
		t.Fatal(e)
	}
	w.Write([]byte("bad"))
	z.Close()
	f.Close()
	if Expand(src, filepath.Join(dir, "target")) == nil {
		t.Fatal("allowed traversal")
	}
	if _, e = os.Stat(filepath.Join(dir, "extra")); !os.IsNotExist(e) {
		t.Fatal("unexpected file")
	}
}
func TestInstallerLifecycle(t *testing.T) {
	setup := os.Getenv("P2A_SETUP")
	if setup == "" {
		t.Skip("private package fixture")
	}
	root := filepath.Join(t.TempDir(), "客户 测试")
	if e := Install(setup, root); e != nil {
		t.Fatal(e)
	}
	app := filepath.Join(root, "program")
	sent, err := PackageProduct(setup)
	if err != nil {
		t.Fatal(err)
	}
	installed, err := InstalledProduct(app)
	if err != nil || sent != installed {
		t.Fatalf("installer changed product metadata %v", err)
	}
	if e := probe.ValidateBundle(filepath.Join(app, "app")); e != nil {
		t.Fatal(e)
	}
	stop, e := probe.Lock(filepath.Join(root, "studio"))
	if e != nil {
		t.Fatal(e)
	}
	if Install(setup, root) == nil || Uninstall(root) == nil {
		t.Fatal("allowed while open")
	}
	stop()
	data := filepath.Join(root, "current")
	if src := os.Getenv("P2A_STOPPED_TEST_DATA"); src != "" {
		if e = os.CopyFS(data, os.DirFS(src)); e != nil {
			t.Fatal(e)
		}
		if e = Install(setup, root); e != nil {
			t.Fatal(e)
		}
		if len(probe.Backups(root)) != 1 {
			t.Fatal("missing upgrade backup")
		}
		if _, e = probe.Manage(root, "restore", probe.Backups(root)[0]); e != nil {
			t.Fatal(e)
		}
	} else if e = os.Mkdir(data, 0700); e != nil {
		t.Fatal(e)
	}
	marker := filepath.Join(data, "keep")
	if e = os.WriteFile(marker, []byte("data"), 0600); e != nil {
		t.Fatal(e)
	}
	extra := filepath.Join(app, "external.txt")
	if e = os.WriteFile(extra, []byte("note"), 0600); e != nil {
		t.Fatal(e)
	}
	if Uninstall(root) == nil {
		t.Fatal("removed unknown file")
	}
	if e = os.Remove(extra); e != nil {
		t.Fatal(e)
	}
	if e = Uninstall(root); e != nil {
		t.Fatal(e)
	}
	if b, e := os.ReadFile(marker); e != nil || string(b) != "data" {
		t.Fatal("lost data")
	}
	if _, e = os.Stat(app); !os.IsNotExist(e) {
		t.Fatal("program still present")
	}
}

func TestExportLocation(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "bundle")
	if err := os.Mkdir(src, 0700); err != nil {
		t.Fatal(err)
	}
	if err := checkExportLocation(filepath.Join(dir, "bundle-export", "app.exe"), src); err != nil {
		t.Fatal(err)
	}
	if err := checkExportLocation(filepath.Join(src, "app.exe"), src); err == nil {
		t.Fatal("accepted recursive package")
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(src, alias); err == nil {
		if err := checkExportLocation(filepath.Join(alias, "out", "app.exe"), src); err == nil {
			t.Fatal("accepted recursive package through alias")
		}
	}
}

func TestOutputNameMatchesTarget(t *testing.T) {
	for _, ext := range []string{".exe", ".zip"} {
		for _, name := range []string{"app", ".exe", ".zip", "app.zip.exe.md", "wrong\nname" + ext, " " + ext, "app" + ext + " "} {
			if checkOutputName(name, ext) == nil {
				t.Errorf("accepted %q", name)
			}
		}
		if err := checkOutputName(filepath.Join("new", "测试 app"+ext), ext); err != nil {
			t.Fatal(err)
		}
	}
	if checkOutputName("app.zip", ".exe") == nil || checkOutputName("app.exe", ".zip") == nil {
		t.Fatal("accepted wrong platform extension")
	}
	if err := checkOutputName("Demo.EXE", ".exe"); err != nil {
		t.Fatal(err)
	}
}
