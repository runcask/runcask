package main

import (
	"archive/zip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"project2app/internal/update"
	"testing"
)

func TestAutoChannel(t *testing.T) {
	s := library(t)
	s.ctx, s.shutdown = context.WithCancel(t.Context())
	defer s.shutdown()
	for _, n := range []string{"distribution.json", "distribution.version"} {
		if e := os.WriteFile(filepath.Join(s.base, n), []byte("test"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	r := t.TempDir()
	f, e := os.Create(filepath.Join(r, "new.zip"))
	if e != nil {
		t.Fatal(e)
	}
	w := zip.NewWriter(f)
	v, _ := w.Create("Project2App/distribution.version")
	var major, minor, patch int
	if _, err := fmt.Sscanf(update.Version, "%d.%d.%d", &major, &minor, &patch); err != nil {
		t.Fatal(err)
	}
	next := fmt.Sprintf("%d.%d.%d", major, minor, patch+1)
	if _, err := v.Write([]byte(next)); err != nil {
		t.Fatal(err)
	}
	w.Close()
	f.Close()
	pub, k, _ := ed25519.GenerateKey(rand.Reader)
	doc, e := update.Sign(f.Name(), k)
	if e != nil {
		t.Fatal(e)
	}
	if e = writeUpdate(r, "feed.json", doc); e != nil {
		t.Fatal(e)
	}
	s.initUpdates()
	if s.v.Updates.Source.Auto {
		t.Fatal("default subscription")
	}
	if e = s.dispatch(request{Action: "saveUpdates", UpdateFeed: filepath.Join(r, "feed.json"), UpdateKey: base64.StdEncoding.EncodeToString(pub), AutoUpdate: true}); e != nil {
		t.Fatal(e)
	}
	s.updates.wg.Wait()
	if s.v.Updates.Target != next {
		t.Fatal(s.v.Updates.Status)
	}
	other := &studio{home: s.home, base: s.base, ctx: s.ctx}
	other.v.Mode = "builder"
	other.initUpdates()
	other.updates.wg.Wait()
	if other.v.Updates.Target != next {
		t.Fatal("not automatic")
	}
	if other.do("installUpdate", doc.Entry.Version) == nil {
		t.Fatal("version alone authorized installation")
	}
	other.Lock()
	other.beginCheck()
	e = other.updateAction(request{Action: "cancelUpdate"})
	other.Unlock()
	other.updates.wg.Wait()
	if e != nil || other.updates.pending != nil || other.v.Updates.Checking || !other.v.Updates.Source.Auto {
		t.Fatal("cancel", e)
	}
	// Simulate a signed feed withdrawing the offered update.
	other.v.Updates.Current = doc.Entry.Version
	if e = other.do("checkUpdates", ""); e != nil {
		t.Fatal(e)
	}
	other.updates.wg.Wait()
	if other.updates.pending != nil || other.v.Updates.Target != "" || other.v.Updates.Bytes != 0 {
		t.Error("stale pending update")
	}
	if other.do("disableUpdates", "") != nil || other.updates.pending != nil || other.v.Updates.Source.Auto {
		t.Fatal("unsubscribe")
	}
}
