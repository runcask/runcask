package update

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runcask/internal/probe"
	"runcask/internal/release"
	"strings"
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
func TestMacReceiptEditions(t *testing.T) {
	root := t.TempDir()
	receipt := filepath.Join(root, "distribution.json")
	hashes := make(map[string]string)
	for _, name := range requiredMacFiles {
		hashes[name] = "sum"
	}
	check := func(want bool) {
		t.Helper()
		data, err := json.Marshal(hashes)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(receipt, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = readMacReceipt(root); (err == nil) != want {
			t.Fatalf("valid=%v, err=%v", want, err)
		}
	}
	check(false)
	hashes["tools/windows-deps.sh"] = "sum"
	check(true)
	for i, name := range offlineMacFiles {
		hashes[name] = "sum"
		check(i == len(offlineMacFiles)-1)
	}
	delete(hashes, "tools/windows-deps.sh")
	check(true) // older full distribution
	hashes[offlineMacFiles[0]] = ""
	check(false)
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
	download := filepath.Join(root, filepath.FromSlash(offlineMacFiles[0]))
	lite := hashes[offlineMacFiles[0]] == ""
	if lite {
		if err := os.MkdirAll(filepath.Dir(download), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(download, []byte("local download"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if e = ApplyMac(t.Context(), root, folder, src, d, "1.0.0"); e != nil {
		t.Fatal(e)
	}
	real, _ := filepath.EvalSymlinks(root)
	if e = checkMac(t.Context(), real, Version); e != nil {
		t.Fatal(e)
	}
	if lite {
		if b, err := os.ReadFile(download); err != nil || string(b) != "local download" {
			t.Fatal("Lite update changed locally fetched component", err)
		}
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

func TestMacDynamicManifestSwapAddRemoveAndRollback(t *testing.T) {
	base := t.TempDir()
	fresh := t.TempDir()
	backup := t.TempDir()

	writeFile := func(root, rel, body string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}

	// Old version has tools/old.sh and Runcask.app/v1; new version removes tools/old.sh and adds tools/new.sh.
	writeFile(base, "bin/studio", "old-bin")
	writeFile(base, "tools/old.sh", "old-tool")
	writeFile(base, "Runcask.app/Contents/Info.plist", "v1")
	writeFile(base, "distribution.json", `{"old":1}`)
	writeFile(base, "examples/user.txt", "keep-me")

	writeFile(fresh, "bin/studio", "new-bin")
	writeFile(fresh, "tools/new.sh", "new-tool")
	writeFile(fresh, "Runcask.app/Contents/Info.plist", "v2")
	writeFile(fresh, "distribution.json", `{"new":2}`)

	oldHashes := map[string]string{
		"bin/studio":                      "h1",
		"tools/old.sh":                    "h2",
		"Runcask.app/Contents/Info.plist": "h3",
	}
	newHashes := map[string]string{
		"bin/studio":                      "n1",
		"tools/new.sh":                    "n2",
		"Runcask.app/Contents/Info.plist": "n3",
	}
	items := planMacSwap(oldHashes, newHashes)

	// 1. Rollback on validation error must restore old files and remove newly added file from base.
	if err := swapMac(base, fresh, backup, items, func() error { return os.ErrInvalid }); err == nil {
		t.Fatal("expected rollback error")
	}
	if b, err := os.ReadFile(filepath.Join(base, "bin/studio")); err != nil || string(b) != "old-bin" {
		t.Fatalf("rollback failed to restore bin/studio: %q %v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(base, "tools/old.sh")); err != nil || string(b) != "old-tool" {
		t.Fatalf("rollback failed to restore removed tools/old.sh: %q %v", b, err)
	}
	if _, err := os.Lstat(filepath.Join(base, "tools/new.sh")); !os.IsNotExist(err) {
		t.Fatalf("rollback left newly added tools/new.sh in base: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fresh, "tools/new.sh")); err != nil {
		t.Fatalf("rollback failed to return tools/new.sh to fresh: %v", err)
	}

	// 2. Refuse to clobber an unmanaged file sitting at a newly added managed path.
	unmanaged := filepath.Join(base, "tools/new.sh")
	if err := os.WriteFile(unmanaged, []byte("user-custom"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := swapMac(base, fresh, t.TempDir(), items, func() error { return nil }); err == nil {
		t.Fatal("swapMac overwrote unmanaged file at newly added path")
	}
	if b, err := os.ReadFile(unmanaged); err != nil || string(b) != "user-custom" {
		t.Fatalf("unmanaged file damaged: %q %v", b, err)
	}
	if err := os.Remove(unmanaged); err != nil {
		t.Fatal(err)
	}

	// 3. Normal swap adds tools/new.sh, archives tools/old.sh in backup, preserves examples/user.txt.
	backupOK := t.TempDir()
	if err := swapMac(base, fresh, backupOK, items, func() error { return nil }); err != nil {
		t.Fatalf("swapMac failed: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(base, "tools/new.sh")); err != nil || string(b) != "new-tool" {
		t.Fatalf("added tools/new.sh missing: %q %v", b, err)
	}
	if _, err := os.Lstat(filepath.Join(base, "tools/old.sh")); !os.IsNotExist(err) {
		t.Fatalf("removed tools/old.sh still in base: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(backupOK, "tools/old.sh")); err != nil || string(b) != "old-tool" {
		t.Fatalf("removed tools/old.sh not archived in backup: %q %v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(base, "examples/user.txt")); err != nil || string(b) != "keep-me" {
		t.Fatalf("examples/user.txt lost: %q %v", b, err)
	}
}

// TestRealPriorMacClientUpgrade launches the ACTUAL prior Mac distribution's bin/studio
// binary and exercises its real /api update flow end-to-end against P2A_MAC_INSTALLER.
func TestRealPriorMacClientUpgrade(t *testing.T) {
	oldPath, newPath := os.Getenv("P2A_OLD_MAC_INSTALLER"), os.Getenv("P2A_MAC_INSTALLER")
	if oldPath == "" || newPath == "" {
		t.Skip("requires P2A_OLD_MAC_INSTALLER and P2A_MAC_INSTALLER")
	}
	work := t.TempDir()
	if err := exec.Command("/usr/bin/ditto", "-x", "-k", oldPath, work).Run(); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(work, "Runcask")
	oldVerBytes, err := os.ReadFile(filepath.Join(root, "distribution.version"))
	if err != nil {
		t.Fatal(err)
	}
	oldVer := strings.TrimSpace(string(oldVerBytes))
	userKeep := filepath.Join(root, "examples", "keep.txt")
	if err := os.MkdirAll(filepath.Dir(userKeep), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userKeep, []byte("keep-real-upgrade"), 0600); err != nil {
		t.Fatal(err)
	}

	// Publish signed feed for newPath.
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Sign(newPath, priv)
	if err != nil {
		t.Fatal(err)
	}
	feedDir := t.TempDir()
	dstPkg := filepath.Join(feedDir, doc.Entry.File)
	if err := os.Link(newPath, dstPkg); err != nil {
		in, err := os.Open(newPath)
		if err != nil {
			t.Fatal(err)
		}
		out, err := os.Create(dstPkg)
		if err != nil {
			in.Close()
			t.Fatal(err)
		}
		_, err = io.Copy(out, in)
		in.Close()
		out.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	feedPath := filepath.Join(feedDir, "mac-feed.json")
	feedBytes, _ := json.Marshal(doc)
	if err := os.WriteFile(feedPath, feedBytes, 0600); err != nil {
		t.Fatal(err)
	}

	// Older and newer clients use different data-root environment names.
	dataDir := t.TempDir()
	cmd := exec.Command(filepath.Join(root, "bin", "studio"))
	cmd.Dir = root
	cmd.Env = append(os.Environ(),
		"RUNCASK_DATA="+dataDir,
		"P2A_DATA="+dataDir,
		"P2A_PANEL=native",
		"P2A_STATE_KEY_DIR="+filepath.Join(work, "keys"),
		"P2A_C2C="+filepath.Join(work, "empty"),
		"P2A_OPEN_BROWSER=0",
	)
	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start prior studio (%s): %v", oldVer, err)
	}
	// One goroutine owns Wait. Killing the process on failure also unblocks
	// that goroutine. Keep the private launch URL out of test output.
	waitDone := make(chan error, 1)
	go func() { defer close(waitDone); waitDone <- cmd.Wait() }()
	defer func() {
		select {
		case <-waitDone:
		default:
			_ = cmd.Process.Kill()
			<-waitDone
		}
	}()

	urlFile := filepath.Join(dataDir, "studio", "url")
	var launchURL string
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(urlFile); err == nil && strings.HasPrefix(strings.TrimSpace(string(b)), "http://127.0.0.1:") {
			launchURL = strings.TrimSpace(string(b))
			break
		}
		select {
		case exit := <-waitDone:
			t.Fatalf("prior studio (%s) exited before startup: %v", oldVer, exit)
		case <-time.After(100 * time.Millisecond):
		}
	}
	if launchURL == "" {
		t.Fatalf("prior studio (%s) did not write launch URL", oldVer)
	}

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	resp, err := client.Get(launchURL)
	if err != nil {
		t.Fatal(err)
	}
	htmlBody, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("failed to redeem launch URL: status=%d err=%v", resp.StatusCode, err)
	}
	nonceRe := regexp.MustCompile(`<script nonce="([0-9a-f]+)">`)
	m := nonceRe.FindSubmatch(htmlBody)
	if m == nil {
		t.Fatalf("failed to extract CSRF nonce from prior studio HTML")
	}
	nonce := string(m[1])
	finalURL := resp.Request.URL
	origin := finalURL.Scheme + "://" + finalURL.Host
	apiURL := (&url.URL{Scheme: finalURL.Scheme, Host: finalURL.Host, Path: finalURL.Path + "api"}).String()

	callAPI := func(payload map[string]any) map[string]any {
		t.Helper()
		b, _ := json.Marshal(payload)
		req, err := http.NewRequest("POST", apiURL, bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", origin)
		req.Header.Set("X-Studio", nonce)
		req.Header.Set("Content-Type", "application/json")
		r, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		raw, _ := io.ReadAll(r.Body)
		if r.StatusCode != 200 {
			t.Fatalf("API %v returned %d: %s", payload["Action"], r.StatusCode, string(raw))
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("API decode failed: %v", err)
		}
		return out
	}

	// 1. Save update source & trigger real download + signature verification in the prior client.
	callAPI(map[string]any{
		"Action":     "saveUpdates",
		"UpdateFeed": feedPath,
		"UpdateKey":  base64.StdEncoding.EncodeToString(pub),
		"AutoUpdate": false,
	})

	var targetDigest string
	pollDeadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(pollDeadline) {
		state := callAPI(map[string]any{"Action": ""})
		upd, _ := state["Updates"].(map[string]any)
		checking, _ := upd["Checking"].(bool)
		target, _ := upd["Target"].(string)
		digest, _ := upd["Digest"].(string)
		status, _ := upd["Status"].(string)
		if !checking {
			if target == doc.Entry.Version && digest == doc.Entry.SHA256 {
				targetDigest = digest
				break
			}
			t.Fatalf("prior studio (%s) check finished without target %s: target=%q status=%q", oldVer, doc.Entry.Version, target, status)
		}
		time.Sleep(250 * time.Millisecond)
	}
	if targetDigest == "" {
		t.Fatalf("timed out waiting for prior studio (%s) to verify update", oldVer)
	}

	// 2. Request installUpdate so the REAL prior client shuts down and runs its own ApplyMac!
	callAPI(map[string]any{"Action": "installUpdate", "ID": targetDigest})

	select {
	case err := <-waitDone:
		if err != nil {
			t.Fatalf("prior studio exited with error: %v", err)
		}
	case <-time.After(60 * time.Second):
		t.Fatalf("prior studio did not finish update within 60s")
	}

	// 3. Inspect result.json, distribution.version, new binary version, and preserved user file!
	results, _ := filepath.Glob(filepath.Join(dataDir, "studio", "updates", "mac-*", "result.json"))
	if len(results) != 1 {
		t.Fatalf("expected 1 update result.json, got %v", results)
	}
	var resultText string
	rawRes, err := os.ReadFile(results[0])
	if err != nil || json.Unmarshal(rawRes, &resultText) != nil {
		t.Fatalf("failed reading result.json: %q %v", rawRes, err)
	}
	if resultText != "已安装 "+doc.Entry.Version {
		t.Fatalf("real prior client (%s -> %s) update failed: result.json=%q", oldVer, doc.Entry.Version, resultText)
	}
	gotVerBytes, err := os.ReadFile(filepath.Join(root, "distribution.version"))
	if err != nil || strings.TrimSpace(string(gotVerBytes)) != doc.Entry.Version {
		t.Fatalf("distribution.version after real prior upgrade = %q (want %q), err=%v", strings.TrimSpace(string(gotVerBytes)), doc.Entry.Version, err)
	}
	verOut, err := exec.Command(filepath.Join(root, "bin", "studio"), "--version").Output()
	if err != nil || strings.TrimSpace(string(verOut)) != doc.Entry.Version {
		t.Fatalf("upgraded bin/studio --version = %q (want %q), err=%v", strings.TrimSpace(string(verOut)), doc.Entry.Version, err)
	}
	if b, err := os.ReadFile(userKeep); err != nil || string(b) != "keep-real-upgrade" {
		t.Fatalf("user file in examples/ lost during real upgrade: %q %v", b, err)
	}
	realRoot, _ := filepath.EvalSymlinks(root)
	if err := checkMac(t.Context(), realRoot, doc.Entry.Version); err != nil {
		t.Fatalf("post-upgrade checkMac failed: %v", err)
	}
}
