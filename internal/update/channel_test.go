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
	"runcask/internal/release"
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
	v, _ := w.Create("Runcask/distribution.version")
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

func TestLegacyProject2AppFeedCompatibility(t *testing.T) {
	dir := t.TempDir()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)

	// 1. Legacy Mac ZIP ("Project2App/distribution.version") + legacy prefix ("Project2App feed v1\n") + LegacyMacID
	legacyZip := filepath.Join(dir, "Project2App-1.5.3-Mac.zip")
	f, err := os.Create(legacyZip)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	v, _ := w.Create("Project2App/distribution.version")
	_, _ = v.Write([]byte("1.5.3\n"))
	if w.Close() != nil || f.Close() != nil {
		t.Fatal("zip")
	}
	id, ver, err := Identify(legacyZip, true)
	if err != nil || id != LegacyMacID || ver != "1.5.3" {
		t.Fatalf("Identify legacy mac zip = (%q, %q, %v)", id, ver, err)
	}
	st, _ := os.Stat(legacyZip)
	sum, err := release.HashContext(t.Context(), legacyZip)
	if err != nil {
		t.Fatal(err)
	}
	entry := Entry{ID: LegacyMacID, Version: "1.5.3", File: filepath.Base(legacyZip), SHA256: sum, Bytes: st.Size()}
	legacyDoc := Document{
		Entry:     entry,
		Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, entry.legacyPayload())),
	}
	feed := filepath.Join(dir, "mac-feed.json")
	raw, _ := json.Marshal(legacyDoc)
	if err := os.WriteFile(feed, raw, 0600); err != nil {
		t.Fatal(err)
	}

	// New Runcask client (MacID) must accept the legacy feed & archive, while rejecting bad signatures or wrong IDs.
	got, err := Fetch(t.Context(), Source{Feed: feed, Key: pubB64}, MacID, "1.5.0", t.TempDir())
	if err != nil || got != legacyDoc {
		t.Fatalf("Runcask client rejected valid legacy Mac feed: %v", err)
	}
	if _, err := Fetch(t.Context(), Source{Feed: feed, Key: pubB64}, "C2C", "1.5.0", t.TempDir()); err == nil {
		t.Fatal("legacy Mac feed accepted for non-Mac product ID")
	}
	badSig := legacyDoc
	badSig.Entry.Version = "1.5.9"
	if verify(Source{Feed: feed, Key: pubB64}, badSig, MacID, "1.5.0") == nil {
		t.Fatal("accepted tampered legacy feed")
	}

	// 2. Publisher upgrading the legacy Mac feed to a new Runcask 1.5.5 Mac ZIP with the SAME key must succeed!
	keyFile := filepath.Join(t.TempDir(), "mac.key")
	if err := os.WriteFile(keyFile, priv.Seed(), 0600); err != nil {
		t.Fatal(err)
	}
	newZip := filepath.Join(dir, "Runcask-1.5.5-Mac.zip")
	nf, err := os.Create(newZip)
	if err != nil {
		t.Fatal(err)
	}
	nw := zip.NewWriter(nf)
	nv, _ := nw.Create("Runcask/distribution.version")
	_, _ = nv.Write([]byte("1.5.5\n"))
	if nw.Close() != nil || nf.Close() != nil {
		t.Fatal("new zip")
	}
	upgraded, _, err := PublishFeed(t.Context(), keyFile, newZip, feed, "", "")
	if err != nil {
		t.Fatalf("PublishFeed failed upgrading legacy Mac feed: %v", err)
	}
	if upgraded.Entry.ID != MacID || upgraded.Entry.Version != "1.5.5" {
		t.Fatalf("unexpected upgraded entry: %+v", upgraded.Entry)
	}
	// Verify upgraded feed is now signed with new "Runcask feed v1\n" prefix.
	sigBytes, _ := base64.StdEncoding.DecodeString(upgraded.Signature)
	if !ed25519.Verify(pub, upgraded.Entry.payload(), sigBytes) {
		t.Fatal("upgraded feed was not signed with Runcask feed v1 prefix")
	}

	// 3. Downgrade against legacy feed must still fail, and wrong key must still fail.
	otherKey := filepath.Join(t.TempDir(), "other.key")
	if _, err := CreatePublisherKey(otherKey); err != nil {
		t.Fatal(err)
	}
	if _, _, err := PublishFeed(t.Context(), otherKey, newZip, feed, "", ""); err == nil {
		t.Fatal("wrong publisher key overwrote feed")
	}

	// 4. SignLegacy must accept legacy-format packages (and produce signatures verifiable with
	// legacy "Project2App feed v1\n" prefix), while rejecting Runcask-format packages.
	legacySigned, err := SignLegacy(legacyZip, priv)
	if err != nil {
		t.Fatalf("SignLegacy rejected legacy Mac zip: %v", err)
	}
	legacySigBytes, _ := base64.StdEncoding.DecodeString(legacySigned.Signature)
	if !ed25519.Verify(pub, legacySigned.Entry.legacyPayload(), legacySigBytes) {
		t.Fatal("SignLegacy did not sign with legacy Project2App feed v1 prefix")
	}
	if _, err := SignLegacy(newZip, priv); err == nil {
		t.Fatal("SignLegacy erroneously accepted Runcask-format Mac zip")
	}
}
