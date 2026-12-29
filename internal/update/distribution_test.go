package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runcask/internal/probe"
	"runcask/internal/release"
	"testing"
	"time"
)

func signedFixture(t *testing.T, path, current string) (Source, Document, string) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	d, err := Sign(path, key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	f, e := os.Create(filepath.Join(dir, d.Entry.File))
	if e != nil {
		t.Fatal(e)
	}
	input, e := os.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer input.Close()
	if _, e = f.ReadFrom(input); e != nil {
		t.Fatal(e)
	}
	f.Close()
	src := Source{filepath.Join(dir, "index.json"), base64.StdEncoding.EncodeToString(pub), true}
	b, _ := json.Marshal(d)
	if e = os.WriteFile(src.Feed, b, 0600); e != nil {
		t.Fatal(e)
	}
	dest := t.TempDir()
	got, e := Fetch(t.Context(), src, d.Entry.ID, current, dest)
	if e != nil || got != d {
		t.Fatal(e)
	}
	return src, got, dest
}
func TestWindowsUpdateInstall(t *testing.T) {
	old, next := os.Getenv("P2A_OLD_INSTALLER"), os.Getenv("P2A_NEW_INSTALLER")
	if old == "" || next == "" {
		t.Skip("requires matching versioned installers")
	}
	root := t.TempDir()
	if e := release.Install(old, root); e != nil {
		t.Fatal(e)
	}
	app := filepath.Join(root, "program")
	product, e := release.InstalledProduct(app)
	if e != nil {
		t.Fatal(e)
	}
	src, d, folder := signedFixture(t, next, product.Version)
	cfg := probe.Config{Bundle: filepath.Join(app, "app"), JavaHome: os.Getenv("P2A_JAVA")}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	hit := false
	if e = probe.Persistent(ctx, cfg, root, func(string) {}, func(string) { hit = true; cancel() }); e != nil || !hit {
		t.Fatal("failed to seed", e)
	}
	custom := filepath.Join(app, "local.txt")
	if e = os.WriteFile(custom, []byte("local"), 0600); e != nil {
		t.Fatal(e)
	}
	if ApplyWindows(t.Context(), root, folder, src, d) == nil {
		t.Fatal("modified tree replaced")
	}
	if e = os.Remove(custom); e != nil {
		t.Fatal(e)
	}
	if e = ApplyWindows(t.Context(), root, folder, src, d); e != nil {
		t.Fatal(e)
	}
	p, e := release.InstalledProduct(app)
	if e != nil || p.Version != d.Entry.Version || len(probe.Backups(root)) != 1 {
		t.Fatal("upgrade did not preserve data", e)
	}
	if old, _ := filepath.Glob(filepath.Join(root, ".install-*-previous")); len(old) != 0 {
		t.Fatal("leaked old program")
	}
	if ApplyWindows(t.Context(), root, folder, src, d) != ErrCurrent {
		t.Fatal("accepted replay")
	}
}
func TestMacUpdateInstall(t *testing.T) {
	path := os.Getenv("P2A_MAC_INSTALLER")
	if path == "" {
		t.Skip("requires distribution")
	}
	src, d, folder := signedFixture(t, path, "1.0.0")
	base := t.TempDir()
	if e := exec.Command("/usr/bin/ditto", "-x", "-k", path, base).Run(); e != nil {
		t.Fatal(e)
	}
	root := filepath.Join(base, "Runcask")
	// Simulate a prior distribution receipt on a disposable copy.
	file := filepath.Join(root, "distribution.version")
	if e := os.WriteFile(file, []byte("1.0.0\n"), 0600); e != nil {
		t.Fatal(e)
	}
	receipt := filepath.Join(root, "distribution.json")
	data, e := os.ReadFile(receipt)
	if e != nil {
		t.Fatal(e)
	}
	var hashes map[string]string
	if e = json.Unmarshal(data, &hashes); e != nil {
		t.Fatal(e)
	}
	hashes["distribution.version"], e = release.HashContext(t.Context(), file)
	if e != nil {
		t.Fatal(e)
	}
	data, _ = json.Marshal(hashes)
	if e = os.WriteFile(receipt, data, 0600); e != nil {
		t.Fatal(e)
	}
	user := filepath.Join(root, "examples", "keep.txt")
	if e = os.WriteFile(user, []byte("keep"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = ApplyMac(t.Context(), root, folder, src, d, "1.0.0"); e != nil {
		t.Fatal(e)
	}
	real, _ := filepath.EvalSymlinks(root)
	if e = checkMac(t.Context(), real, Version); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(user)
	if e != nil || string(b) != "keep" {
		t.Fatal("example edits lost")
	}
	prev, _ := filepath.Glob(filepath.Join(root, ".previous-1.0.0-*"))
	if len(prev) != 1 {
		t.Fatal("prior version not saved")
	}
}

func TestMacUpgradeFromPriorReleaseAddsWindowsDepsScript(t *testing.T) {
	oldPath, newPath := os.Getenv("P2A_OLD_MAC_INSTALLER"), os.Getenv("P2A_MAC_INSTALLER")
	if oldPath == "" || newPath == "" {
		t.Skip("requires old and new Mac distributions")
	}
	base := t.TempDir()
	if e := exec.Command("/usr/bin/ditto", "-x", "-k", oldPath, base).Run(); e != nil {
		t.Fatal(e)
	}
	root := filepath.Join(base, "Runcask")
	oldVerBytes, err := os.ReadFile(filepath.Join(root, "distribution.version"))
	if err != nil {
		t.Fatal(err)
	}
	oldVer := string(oldVerBytes[:len(oldVerBytes)-1])
	src, d, folder := signedFixture(t, newPath, oldVer)
	if err := ApplyMac(t.Context(), root, folder, src, d, oldVer); err != nil {
		t.Fatalf("ApplyMac failed upgrading %s -> %s: %v", oldVer, d.Entry.Version, err)
	}
	if _, err := os.Stat(filepath.Join(root, "tools", "windows-deps.sh")); err != nil {
		t.Fatalf("upgraded Mac distribution missing tools/windows-deps.sh: %v", err)
	}
	real, _ := filepath.EvalSymlinks(root)
	if err := checkMac(t.Context(), real, d.Entry.Version); err != nil {
		t.Fatalf("post-upgrade checkMac failed: %v", err)
	}
}
