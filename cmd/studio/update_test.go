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
	"runcask/internal/update"
	"runtime"
	"testing"
	"time"
)

func TestDesktopUpdateSupport(t *testing.T) {
	s := library(t)
	s.v.Mode = "desktop"
	s.ctx = t.Context()
	s.initUpdates()
	if s.v.Updates.Available != (runtime.GOOS == "windows") {
		t.Fatalf("incorrect desktop update channel: %+v", s.v.Updates)
	}
	if runtime.GOOS != "windows" {
		if s.v.Updates.Status == "" || s.updateAction(request{Action: "disableUpdates"}) == nil {
			t.Fatal("standalone Mac app exposed a program update action")
		}
	}
}

func TestAutoChannel(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS builder self-update channel test")
	}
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
	v, _ := w.Create("Runcask/distribution.version")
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

func TestMacDistributionInheritsUpdateSourceAndRespectsDisable(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS distribution update inheritance test")
	}
	home := t.TempDir()
	oldBase := filepath.Join(t.TempDir(), "Project2App")
	newBase := filepath.Join(t.TempDir(), "Runcask")
	for _, b := range []string{oldBase, newBase} {
		if err := os.MkdirAll(b, 0700); err != nil {
			t.Fatal(err)
		}
		for _, n := range []string{"distribution.json", "distribution.version"} {
			if err := os.WriteFile(filepath.Join(b, n), []byte("test"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	feed := filepath.Join(t.TempDir(), "feed.json")
	if err := os.WriteFile(feed, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	oldStudio := &studio{home: home, base: oldBase, ctx: ctx}
	oldStudio.v.Mode = "builder"
	oldStudio.initUpdates()
	if err := oldStudio.dispatch(request{Action: "saveUpdates", UpdateFeed: feed, UpdateKey: base64.StdEncoding.EncodeToString(pub), AutoUpdate: false}); err != nil {
		t.Fatal(err)
	}
	oldStudio.updates.wg.Wait()

	// Unpacking Runcask in a new directory must automatically inherit the unambiguous subscription!
	newStudio := &studio{home: home, base: newBase, ctx: ctx}
	newStudio.v.Mode = "builder"
	newStudio.initUpdates()
	newStudio.updates.wg.Wait()
	if newStudio.v.Updates.Source.Feed != feed || newStudio.v.Updates.Source.Key != base64.StdEncoding.EncodeToString(pub) {
		t.Fatalf("new Mac distribution did not inherit update source: %+v", newStudio.v.Updates.Source)
	}

	// Explicitly disabling updates in the new directory must NOT re-inherit on next startup!
	if err := newStudio.do("disableUpdates", ""); err != nil {
		t.Fatal(err)
	}
	restarted := &studio{home: home, base: newBase, ctx: ctx}
	restarted.v.Mode = "builder"
	restarted.initUpdates()
	restarted.updates.wg.Wait()
	if restarted.v.Updates.Source.Feed != "" {
		t.Fatalf("re-inherited update source after explicit disable: %+v", restarted.v.Updates.Source)
	}

	// Codex v1.5.5 reproducer: Unpacking a THIRD directory C after B explicitly disabled updates
	// must NOT re-enable updates from A!
	thirdBase := filepath.Join(t.TempDir(), "Runcask-C")
	if err := os.MkdirAll(thirdBase, 0700); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"distribution.json", "distribution.version"} {
		if err := os.WriteFile(filepath.Join(thirdBase, n), []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	thirdStudio := &studio{home: home, base: thirdBase, ctx: ctx}
	thirdStudio.v.Mode = "builder"
	thirdStudio.initUpdates()
	thirdStudio.updates.wg.Wait()
	if thirdStudio.v.Updates.Source.Feed != "" || thirdStudio.v.Updates.Source.Auto {
		t.Fatalf("third directory C re-enabled updates after B disabled them: %+v", thirdStudio.v.Updates.Source)
	}
}

func TestMacUpdateInheritanceMostRecentChoiceAndLegacyAutoConflict(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS distribution update inheritance test")
	}
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	feed := filepath.Join(t.TempDir(), "feed.json")
	if err := os.WriteFile(feed, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	makeDist := func(name string) string {
		t.Helper()
		dir := filepath.Join(t.TempDir(), name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for _, n := range []string{"distribution.json", "distribution.version"} {
			if err := os.WriteFile(filepath.Join(dir, n), []byte("test"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	// 1. User turns Auto ON in A, then explicitly turns Auto OFF in B -> C must inherit Auto=false.
	home1 := t.TempDir()
	dirA, dirB, dirC := makeDist("A"), makeDist("B"), makeDist("C")
	sA := &studio{home: home1, base: dirA, ctx: ctx}
	sA.v.Mode = "builder"
	sA.initUpdates()
	if err := sA.dispatch(request{Action: "saveUpdates", UpdateFeed: feed, UpdateKey: pubB64, AutoUpdate: true}); err != nil {
		t.Fatal(err)
	}
	sA.updates.wg.Wait()

	sB := &studio{home: home1, base: dirB, ctx: ctx}
	sB.v.Mode = "builder"
	sB.initUpdates()
	sB.updates.wg.Wait()
	if !sB.v.Updates.Source.Auto {
		t.Fatalf("expected B to inherit Auto=true from A, got %+v", sB.v.Updates.Source)
	}
	if err := sB.dispatch(request{Action: "saveUpdates", UpdateFeed: feed, UpdateKey: pubB64, AutoUpdate: false}); err != nil {
		t.Fatal(err)
	}
	sB.updates.wg.Wait()

	sC := &studio{home: home1, base: dirC, ctx: ctx}
	sC.v.Mode = "builder"
	sC.initUpdates()
	sC.updates.wg.Wait()
	if sC.v.Updates.Source.Feed != feed || sC.v.Updates.Source.Auto {
		t.Fatalf("expected C to inherit latest explicit Auto=false from B, got %+v", sC.v.Updates.Source)
	}

	// 2. Legacy conflict (no mac-preference.json): two prior dirs have same feed+key but opposite Auto flags -> default Auto=false!
	home2 := t.TempDir()
	updatesRoot := filepath.Join(home2, "studio", "updates")
	if err := writeUpdate(filepath.Join(updatesRoot, "mac-0001"), "source.json", update.Source{Feed: feed, Key: pubB64, Auto: true}); err != nil {
		t.Fatal(err)
	}
	if err := writeUpdate(filepath.Join(updatesRoot, "mac-ffff"), "source.json", update.Source{Feed: feed, Key: pubB64, Auto: false}); err != nil {
		t.Fatal(err)
	}
	sLegacy := &studio{home: home2, base: makeDist("LegacyNew"), ctx: ctx}
	sLegacy.v.Mode = "builder"
	sLegacy.initUpdates()
	sLegacy.updates.wg.Wait()
	if sLegacy.v.Updates.Source.Feed != feed || sLegacy.v.Updates.Source.Auto {
		t.Fatalf("legacy Auto conflict should inherit feed with Auto=false, got %+v", sLegacy.v.Updates.Source)
	}

	// 3. Legacy disable conflict (no mac-preference.json): one prior dir enabled, one explicitly disabled -> stay disabled!
	home3 := t.TempDir()
	updatesRoot3 := filepath.Join(home3, "studio", "updates")
	if err := writeUpdate(filepath.Join(updatesRoot3, "mac-0001"), "source.json", update.Source{Feed: feed, Key: pubB64, Auto: true}); err != nil {
		t.Fatal(err)
	}
	if err := writeUpdate(filepath.Join(updatesRoot3, "mac-ffff"), "source.json", update.Source{}); err != nil {
		t.Fatal(err)
	}
	sLegacyOff := &studio{home: home3, base: makeDist("LegacyOffNew"), ctx: ctx}
	sLegacyOff.v.Mode = "builder"
	sLegacyOff.initUpdates()
	sLegacyOff.updates.wg.Wait()
	if sLegacyOff.v.Updates.Source.Feed != "" || sLegacyOff.v.Updates.Source.Auto {
		t.Fatalf("legacy disabled conflict should stay disabled, got %+v", sLegacyOff.v.Updates.Source)
	}

	// 4. Codex v1.5.6 reproducer: 6-directory sequence A(on) -> B(off) -> C(inherit off)
	// -> D(explicitly re-enable on) -> E(inherit on, later mtime) -> F(must STILL inherit on!).
	home4 := t.TempDir()
	dirA4, dirB4, dirC4, dirD4, dirE4, dirF4 := makeDist("A4"), makeDist("B4"), makeDist("C4"), makeDist("D4"), makeDist("E4"), makeDist("F4")
	runDir := func(dir string) *studio {
		st := &studio{home: home4, base: dir, ctx: ctx}
		st.v.Mode = "builder"
		st.initUpdates()
		st.updates.wg.Wait()
		return st
	}
	a4 := runDir(dirA4)
	if err := a4.dispatch(request{Action: "saveUpdates", UpdateFeed: feed, UpdateKey: pubB64, AutoUpdate: true}); err != nil {
		t.Fatal(err)
	}
	a4.updates.wg.Wait()

	b4 := runDir(dirB4)
	if err := b4.do("disableUpdates", ""); err != nil {
		t.Fatal(err)
	}
	c4 := runDir(dirC4)
	if c4.v.Updates.Source.Feed != "" || c4.v.Updates.Source.Auto {
		t.Fatalf("C4 should inherit disabled state, got %+v", c4.v.Updates.Source)
	}

	d4 := runDir(dirD4)
	if err := d4.dispatch(request{Action: "saveUpdates", UpdateFeed: feed, UpdateKey: pubB64, AutoUpdate: true}); err != nil {
		t.Fatal(err)
	}
	d4.updates.wg.Wait()

	e4 := runDir(dirE4)
	if e4.v.Updates.Source.Feed != feed || !e4.v.Updates.Source.Auto {
		t.Fatalf("E4 should inherit re-enabled Auto=true from D4, got %+v", e4.v.Updates.Source)
	}
	// Advance E4's auto-inherited source.json mtime by +1h to simulate unpacking E later than D!
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(e4.updates.dir, "source.json"), future, future); err != nil {
		t.Fatal(err)
	}

	f4 := runDir(dirF4)
	if f4.v.Updates.Source.Feed != feed || !f4.v.Updates.Source.Auto {
		t.Fatalf("F4 lost re-enabled preference after E4 auto-inheritance: got %+v", f4.v.Updates.Source)
	}
}
