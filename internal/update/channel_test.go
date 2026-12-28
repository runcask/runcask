package update

import (
	"archive/zip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func fixture(t *testing.T) (Source, Document, string) {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "小应用 2.zip")
	f, e := os.Create(file)
	if e != nil {
		t.Fatal(e)
	}
	w := zip.NewWriter(f)
	v, _ := w.Create("Project2App/distribution.version")
	v.Write([]byte("2.0.0"))
	if w.Close() != nil || f.Close() != nil {
		t.Fatal("zip")
	}
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	d, e := Sign(file, key)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(d)
	feed := filepath.Join(dir, "feed.json")
	if e = os.WriteFile(feed, b, 0600); e != nil {
		t.Fatal(e)
	}
	return Source{feed, base64.StdEncoding.EncodeToString(pub), true}, d, t.TempDir()
}
func TestVerifiedCache(t *testing.T) {
	s, d, dir := fixture(t)
	fetch := func() error { _, e := Fetch(t.Context(), s, MacID, "1.1", dir); return e }
	if e := fetch(); e != nil {
		t.Fatal(e)
	}
	original := filepath.Join(filepath.Dir(s.Feed), d.Entry.File)
	b, e := os.ReadFile(original)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(original); e != nil {
		t.Fatal(e)
	}
	if e = fetch(); e != nil {
		t.Error("valid cache required second download", e)
	}
	if e = os.WriteFile(Package(dir, d), make([]byte, len(b)), 0600); e != nil {
		t.Fatal(e)
	}
	if fetch() == nil {
		t.Fatal("bad cache accepted")
	}
	if e = os.WriteFile(original, b, 0600); e != nil {
		t.Fatal(e)
	}
	if e = fetch(); e != nil {
		t.Fatal("failed to repair cache", e)
	}
	if e = Recheck(t.Context(), s, d, MacID, "1.1", dir); e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(s.Feed); e != nil {
		t.Fatal(e)
	}
	if fetch() == nil {
		t.Fatal("cached file bypassed manifest")
	}
}
func TestUpdateProgressCancel(t *testing.T) {
	s, d, dir := fixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var count int
	_, e := FetchProgress(ctx, s, MacID, "1.1", dir, func(done, total int64) {
		if total != d.Entry.Bytes || done > total || done < 0 {
			t.Fatal(done, total)
		}
		count++
		if done > 0 {
			cancel()
		}
	})
	if count < 2 || !errors.Is(e, context.Canceled) {
		t.Fatal(count, e)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("partial files", entries, err)
	}
}
func TestWithdrawnOffer(t *testing.T) {
	s, d, dir := fixture(t)
	ctx := t.Context()
	if _, e := Fetch(ctx, s, MacID, "1.0", dir); e != nil {
		t.Fatal(e)
	}
	if e := confirmOffer(ctx, s, d, MacID, "1.0"); e != nil {
		t.Fatal(e)
	}
	if e := os.Remove(s.Feed); e != nil {
		t.Fatal(e)
	}
	if confirmOffer(ctx, s, d, MacID, "1.0") == nil {
		t.Fatal("missing feed accepted")
	}
	if e := Recheck(ctx, s, d, MacID, "1.0", dir); e != nil {
		t.Fatal("lost local cache")
	}
}
func TestSignedUpdate(t *testing.T) {
	s, d, dir := fixture(t)
	got, e := Fetch(t.Context(), s, MacID, "1.2", dir)
	if e != nil || got != d {
		t.Fatal(e)
	}
	if _, e = Fetch(t.Context(), s, MacID, "2.0", dir); !errors.Is(e, ErrCurrent) {
		t.Fatal(e)
	}
	if _, e = Fetch(t.Context(), s, "C2C", "1.2", dir); e == nil {
		t.Fatal("cross application")
	}
	if !newer("1.10", "1.9") || newer("2.0", "2.0.0") || newer("1.0", "3.0") {
		t.Fatal("comparison")
	}
	bad := d
	bad.Entry.Version = "3.0"
	if verify(s, bad, MacID, "1.2") == nil {
		t.Fatal("unsigned metadata")
	}
	if e = os.WriteFile(Package(dir, d), []byte("broken"), 0600); e != nil {
		t.Fatal(e)
	}
	if Recheck(t.Context(), s, d, MacID, "1.2", dir) == nil {
		t.Fatal("tampered staged file")
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if _, e = Fetch(ctx, s, MacID, "1.2", dir); e == nil {
		t.Fatal("cancel")
	}
	if e = os.WriteFile(filepath.Join(filepath.Dir(s.Feed), d.Entry.File), []byte("bad"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = Fetch(t.Context(), s, MacID, "1.2", dir); e == nil {
		t.Fatal("tampered download")
	}
	s.Feed = "http://example.invalid/feed"
	if s.Validate() == nil {
		t.Fatal("plaintext")
	}
}
