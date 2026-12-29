package update

import (
	"archive/zip"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"runcask/internal/disk"
	"runcask/internal/release"
	"testing"
)

func TestPublishFeedCrashSafeLock(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "pub.key")
	if _, err := CreatePublisherKey(key); err != nil {
		t.Fatal(err)
	}
	pkg := filepath.Join(dir, "app.exe")
	f, err := os.Create(pkg)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	z, err := w.Create("product.json")
	if err != nil {
		t.Fatal(err)
	}
	p := release.DefaultProduct()
	p.Version = "1.2.0"
	if err = json.NewEncoder(z).Encode(p); err != nil || w.Close() != nil || f.Close() != nil {
		t.Fatal("zip")
	}
	sum, err := release.HashContext(t.Context(), pkg)
	if err != nil {
		t.Fatal(err)
	}
	feed := filepath.Join(dir, "update-C2C.json")
	lockPath := filepath.Join(dir, ".update-C2C.json.lock")
	// Simulate stale lock file left behind by a killed process.
	if err := os.WriteFile(lockPath, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := PublishFeed(t.Context(), key, pkg, feed, p.ID, sum); err != nil {
		t.Fatalf("stale lock file blocked PublishFeed: %v", err)
	}
	// Simulate an active concurrent publisher holding the OS lock.
	unlock, err := disk.Lock(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if _, _, err := PublishFeed(t.Context(), key, pkg, feed, p.ID, sum); err == nil {
		t.Fatal("PublishFeed ignored active lock")
	}
}

func TestPublishFeedUpgradesLegacyWindowsFeed(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "pub.key")
	pubB64, err := CreatePublisherKey(key)
	if err != nil {
		t.Fatal(err)
	}
	priv, _, err := readPublisherKey(key)
	if err != nil {
		t.Fatal(err)
	}
	writePkg := func(name, ver string) (string, string, int64) {
		pkg := filepath.Join(dir, name)
		f, err := os.Create(pkg)
		if err != nil {
			t.Fatal(err)
		}
		w := zip.NewWriter(f)
		z, _ := w.Create("product.json")
		p := release.DefaultProduct()
		p.Version = ver
		_ = json.NewEncoder(z).Encode(p)
		_ = w.Close()
		_ = f.Close()
		sum, _ := release.HashContext(t.Context(), pkg)
		st, _ := os.Stat(pkg)
		return pkg, sum, st.Size()
	}

	oldPkg, oldSum, oldSize := writePkg("Old-1.1.0.exe", "1.1.0")
	entry := Entry{ID: "C2C", Version: "1.1.0", File: filepath.Base(oldPkg), SHA256: oldSum, Bytes: oldSize}
	legacySig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, entry.legacyPayload()))
	feed := filepath.Join(dir, "update-C2C.json")
	raw, _ := json.Marshal(Document{Entry: entry, Signature: legacySig})
	if err := os.WriteFile(feed, raw, 0600); err != nil {
		t.Fatal(err)
	}

	// PublishedRelease must recognize the legacy feed!
	got, pubOut, err := PublishedRelease(key, feed, "C2C")
	if err != nil || pubOut != pubB64 || got.Entry.File != "Old-1.1.0.exe" {
		t.Fatalf("PublishedRelease rejected legacy Windows feed: %+v err=%v", got, err)
	}

	// Downgrade (1.0.5) must be rejected.
	lowPkg, lowSum, _ := writePkg("Low-1.0.5.exe", "1.0.5")
	if _, _, err := PublishFeed(t.Context(), key, lowPkg, feed, "C2C", lowSum); err == nil {
		t.Fatal("allowed downgrade over legacy feed")
	}

	// Upgrade (1.2.0) with same key must succeed and re-sign with Runcask feed v1.
	newPkg, newSum, _ := writePkg("New-1.2.0.exe", "1.2.0")
	doc, _, err := PublishFeed(t.Context(), key, newPkg, feed, "C2C", newSum)
	if err != nil || doc.Entry.Version != "1.2.0" {
		t.Fatalf("PublishFeed failed upgrading legacy Windows feed: %+v err=%v", doc, err)
	}
}

func TestPublishFeedSwitchSamePackageToLegacySignature(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "pub.key")
	if _, err := CreatePublisherKey(key); err != nil {
		t.Fatal(err)
	}
	priv, _, err := readPublisherKey(key)
	if err != nil {
		t.Fatal(err)
	}
	pub := priv.Public().(ed25519.PublicKey)

	// Build a legacy-format Windows EXE containing Project2App.exe.
	pkg := filepath.Join(dir, "Legacy-1.2.0.exe")
	f, err := os.Create(pkg)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	z, _ := w.Create("product.json")
	p := release.DefaultProduct()
	p.Version = "1.2.0"
	_ = json.NewEncoder(z).Encode(p)
	l, _ := w.Create(release.LauncherLegacy)
	_, _ = l.Write([]byte("MZ"))
	_ = w.Close()
	_ = f.Close()
	sum, _ := release.HashContext(t.Context(), pkg)
	feed := filepath.Join(dir, "update-C2C.json")

	// 1. First publish with standard Runcask signature.
	doc1, _, err := PublishFeed(t.Context(), key, pkg, feed, "C2C", sum)
	if err != nil {
		t.Fatal(err)
	}
	sig1, _ := base64.StdEncoding.DecodeString(doc1.Signature)
	if !ed25519.Verify(pub, doc1.Entry.payload(), sig1) {
		t.Fatal("initial publish did not use Runcask feed v1 signature")
	}

	// 2. Re-publish the SAME package with PublishFeedLegacy -> MUST rewrite feed on disk with legacy signature!
	doc2, _, err := PublishFeedLegacy(t.Context(), key, pkg, feed, "C2C", sum)
	if err != nil {
		t.Fatalf("PublishFeedLegacy failed switching signature format: %v", err)
	}
	if doc2.Signature == doc1.Signature {
		t.Fatal("PublishFeedLegacy kept old Runcask signature instead of rewriting legacy signature")
	}
	raw, err := os.ReadFile(feed)
	if err != nil {
		t.Fatal(err)
	}
	var onDisk Document
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatal(err)
	}
	sig2, _ := base64.StdEncoding.DecodeString(onDisk.Signature)
	if !ed25519.Verify(pub, onDisk.Entry.legacyPayload(), sig2) {
		t.Fatal("feed on disk does not verify under legacy Project2App feed v1 prefix")
	}
}
