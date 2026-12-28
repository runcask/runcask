package update

import (
	"archive/zip"
	"encoding/json"
	"os"
	"path/filepath"
	"project2app/internal/disk"
	"project2app/internal/release"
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
