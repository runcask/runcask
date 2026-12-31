package main

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runcask/internal/detect"
	"runcask/internal/release"
	"runcask/internal/update"
	"strings"
	"testing"
	"time"
)

func moveToTrash(src, dir string, items []string, commit func() error) error {
	return stageRetirement(src, src, items, func(p string) (string, error) {
		to := filepath.Join(dir, filepath.Base(p))
		return to, os.Rename(p, to)
	}, commit)
}
func TestMissingRetirement(t *testing.T) {
	s := library(t)
	p := s.v.Book.current()
	p.Exports = []artifact{{Name: "a.exe"}, {Name: "b.exe"}, {Name: "c.exe"}, {Name: "gone.exe"}}
	p.Revisions = []revision{{Name: "a"}, {Name: "b"}, {Name: "c"}, {Name: "build-" + p.ID + "-gone"}}
	_, targets := buildRetireSnapshot(t.Context(), s.output, s.v.Book, s.v.Publication)
	if e := s.retire(t.Context(), retireConfirm{Targets: targets}); e != nil {
		t.Fatal(e)
	}
	if len(s.v.Book.current().Exports) != 3 || len(s.v.Book.current().Revisions) != 3 {
		t.Fatal("stale records")
	}
}
func TestTrashRollback(t *testing.T) {
	d, b := t.TempDir(), t.TempDir()
	f := filepath.Join(d, "a")
	if e := os.WriteFile(f, []byte("file"), 0600); e != nil {
		t.Fatal(e)
	}
	fail := func() error { return errors.New("stale") }
	for _, items := range [][]string{{"a"}, {"a", "missing"}, {"../a"}} {
		if moveToTrash(d, b, items, fail) == nil {
			t.Fatal("unsafe move")
		}
		if raw, e := os.ReadFile(f); e != nil || string(raw) != "file" {
			t.Fatal(e)
		}
	}
	if e := moveToTrash(d, b, []string{"a"}, func() error { return nil }); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(f); !os.IsNotExist(e) {
		t.Fatal("move failed")
	}
}

func TestNonReversibleTrashRollbackRestoresFilesAndCatalog(t *testing.T) {
	// 1. Windows flow: commit fails -> OS trash MUST NOT be called, files restored cleanly!
	src := t.TempDir()
	f1 := filepath.Join(src, "old-1.exe")
	f2 := filepath.Join(src, "old-1.exe.sha256")
	if err := os.WriteFile(f1, []byte("installer-bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("checksum-bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	trashCalled := false
	err := stageRetirementFlow(src, src, []string{"old-1.exe", "old-1.exe.sha256"}, nil, func(dir string) (string, error) {
		trashCalled = true
		_ = os.RemoveAll(dir)
		return "", nil
	}, false, func() error {
		return errors.New("save catalog failed")
	}, nil)
	if err == nil {
		t.Fatal("expected commit failure to return error")
	}
	if trashCalled {
		t.Fatal("non-reversible trash was called despite commit failure")
	}
	if got, e := os.ReadFile(f1); e != nil || string(got) != "installer-bytes" {
		t.Fatalf("old-1.exe not restored after commit failure: %q %v", got, e)
	}
	if got, e := os.ReadFile(f2); e != nil || string(got) != "checksum-bytes" {
		t.Fatalf("old-1.exe.sha256 not restored after commit failure: %q %v", got, e)
	}

	// 2. Windows flow: commit succeeds, OS trash fails while staging folder still intact ->
	//    both staged files AND catalog commit MUST be rolled back!
	reverted := false
	err = stageRetirementFlow(src, src, []string{"old-1.exe", "old-1.exe.sha256"}, nil, func(dir string) (string, error) {
		return dir, errors.New("recycle bin unavailable")
	}, false, func() error {
		return nil
	}, func() error {
		reverted = true
		return nil
	})
	if err == nil || !reverted {
		t.Fatalf("expected error + catalog rollback when recycle bin fails, err=%v reverted=%v", err, reverted)
	}
	if got, e := os.ReadFile(f1); e != nil || string(got) != "installer-bytes" {
		t.Fatalf("old-1.exe not restored after recycle bin failure: %q %v", got, e)
	}

	// 3. Windows flow: commit succeeds AND OS trash removes dir (returns "", nil) -> succeeds cleanly!
	err = stageRetirementFlow(src, src, []string{"old-1.exe", "old-1.exe.sha256"}, nil, func(dir string) (string, error) {
		return "", os.RemoveAll(dir)
	}, false, func() error {
		return nil
	}, func() error {
		t.Fatal("rollbackCommit must not run on success")
		return nil
	})
	if err != nil {
		t.Fatalf("expected non-reversible retire success, got %v", err)
	}
	if _, e := os.Stat(f1); !os.IsNotExist(e) {
		t.Fatalf("expected old-1.exe removed after commit+trash, stat err=%v", e)
	}
}
func TestRetainAllExistingAndFindOrphans(t *testing.T) {
	out := t.TempDir()
	var exports []artifact
	for i := range 105 {
		name := fmt.Sprintf("pkg-%03d.exe", i)
		if i < 60 {
			if e := os.WriteFile(filepath.Join(out, name), []byte("x"), 0600); e != nil {
				t.Fatal(e)
			}
		}
		exports = append(exports, artifact{Name: name})
	}
	published := exports[104].Name
	got := pruneMissingExports(exports, out, published)
	// All 60 existing files + published (missing) must be retained; never orphan existing files!
	if len(got) != 61 {
		t.Fatalf("expected 61 retained exports (60 existing + 1 published), got %d", len(got))
	}

	var revs []revision
	for i := range 60 {
		name := fmt.Sprintf("build-C2C-%03d", i)
		if i < 55 {
			if e := os.Mkdir(filepath.Join(out, name), 0700); e != nil {
				t.Fatal(e)
			}
		}
		revs = append(revs, revision{Name: name})
	}
	active := revs[59].Name
	gotRevs := pruneMissingRevisions(revs, out, active)
	if len(gotRevs) != 56 {
		t.Fatalf("expected 56 retained revisions (55 existing + 1 active), got %d", len(gotRevs))
	}

	// Verify findOrphans detects untracked build dirs and untracked project EXEs, ignoring other projects.
	s := library(t)
	s.output = t.TempDir()
	orphanBuild := filepath.Join(s.output, "build-C2C-orphan")
	if err := os.MkdirAll(orphanBuild, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(orphanBuild, "manifest.json"), []byte(`{"Project":{"Version":"`+detect.Version+`"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	writeExe := func(name, id string) {
		f, err := os.Create(filepath.Join(s.output, name))
		if err != nil {
			t.Fatal(err)
		}
		w := zip.NewWriter(f)
		z, _ := w.Create("product.json")
		prod := release.DefaultProduct()
		prod.ID = id
		_ = json.NewEncoder(z).Encode(prod)
		_ = w.Close()
		_ = f.Close()
	}
	writeExe("orphan-c2c.exe", "C2C")
	writeExe("other-proj.exe", "p-0101010101010101")
	orphans := s.scanOrphans()
	if len(orphans) != 2 {
		t.Fatalf("expected 2 orphans (1 build + 1 C2C exe), got %+v", orphans)
	}
}

func writeTestProductExe(t *testing.T, path, id, pad string) string {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	z, err := w.Create("product.json")
	if err != nil {
		t.Fatal(err)
	}
	prod := release.DefaultProduct()
	prod.ID = id
	if err := json.NewEncoder(z).Encode(prod); err != nil {
		t.Fatal(err)
	}
	if pad != "" {
		p, err := w.Create("payload.txt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Write([]byte(pad)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	sum, err := release.HashContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	return sum
}

func TestRetireBindsConfirmedSnapshotAndChecksOrphans(t *testing.T) {
	s := library(t)
	s.output = t.TempDir()
	// 1. Place one verified orphan A and snapshot candidates.
	aPath := filepath.Join(s.output, "orphan-a.exe")
	aSum := writeTestProductExe(t, aPath, "C2C", "aaaa1111")
	if err := os.WriteFile(aPath+".sha256", []byte(aSum+"  orphan-a.exe\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, snap1 := buildRetireSnapshot(t.Context(), s.output, s.v.Book, s.v.Publication)
	if len(snap1) != 1 || snap1[0].Name != "orphan-a.exe" || snap1[0].Checksum != "valid" {
		t.Fatalf("unexpected initial snapshot: %+v", snap1)
	}

	// 2. Codex reproducer 1: add second orphan B before retire executes.
	bPath := filepath.Join(s.output, "orphan-b.exe")
	bSum := writeTestProductExe(t, bPath, "C2C", "bbbb2222")
	if err := os.WriteFile(bPath+".sha256", []byte(bSum+"  orphan-b.exe\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.retire(t.Context(), retireConfirm{Targets: snap1}); err == nil {
		t.Fatal("retire succeeded despite newly added unconfirmed orphan B")
	}
	if _, err := os.Stat(aPath); err != nil {
		t.Fatalf("orphan-a was moved on aborted retire: %v", err)
	}
	if _, err := os.Stat(bPath); err != nil {
		t.Fatalf("orphan-b was moved on aborted retire: %v", err)
	}

	// 3. Snapshot [A, B], then replace A with same-length different content and updated .sha256.
	_, snap2 := buildRetireSnapshot(t.Context(), s.output, s.v.Book, s.v.Publication)
	if len(snap2) != 2 {
		t.Fatalf("expected 2 candidates, got %+v", snap2)
	}
	aSumNew := writeTestProductExe(t, aPath, "C2C", "zzzz9999")
	if err := os.WriteFile(aPath+".sha256", []byte(aSumNew+"  orphan-a.exe\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.retire(t.Context(), retireConfirm{Targets: snap2}); err == nil {
		t.Fatal("retire succeeded despite modified orphan content")
	}
	if _, err := os.Stat(aPath); err != nil {
		t.Fatalf("modified orphan-a was moved: %v", err)
	}

	// 4. Empty target list must be rejected.
	if err := s.retire(t.Context(), retireConfirm{}); err == nil {
		t.Fatal("empty retire confirmation should fail")
	}

	// 5. Orphan without .sha256 requires explicit Unverified confirmation.
	_ = os.Remove(bPath)
	_ = os.Remove(bPath + ".sha256")
	_ = os.Remove(aPath + ".sha256")
	_, snapMissing := buildRetireSnapshot(t.Context(), s.output, s.v.Book, s.v.Publication)
	if len(snapMissing) != 1 || snapMissing[0].Checksum != "missing" {
		t.Fatalf("expected missing checksum state, got %+v", snapMissing)
	}
	if err := s.retire(t.Context(), retireConfirm{Targets: snapMissing, Unverified: false}); err == nil {
		t.Fatal("unverified orphan without explicit confirmation should be rejected")
	}
}

func TestRetireSkipsMismatchedChecksumOrphan(t *testing.T) {
	s := library(t)
	s.output = t.TempDir()
	p := s.v.Book.current()
	p.Exports = []artifact{{Name: "a.exe"}, {Name: "b.exe"}, {Name: "c.exe"}, {Name: "gone.exe"}}

	// Codex reproducer 2: orphan with mismatched .sha256 must never be moved.
	badPath := filepath.Join(s.output, "bad-orphan.exe")
	_ = writeTestProductExe(t, badPath, "C2C", "tampered")
	sidePath := badPath + ".sha256"
	if err := os.WriteFile(sidePath, []byte("0000000000000000000000000000000000000000000000000000000000000000  bad-orphan.exe\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, candidates := buildRetireSnapshot(t.Context(), s.output, s.v.Book, s.v.Publication)
	var validTargets, skipped []retireTarget
	for _, c := range candidates {
		if c.Name == "bad-orphan.exe" {
			if c.Checksum != "mismatch" {
				t.Fatalf("expected mismatch checksum, got %+v", c)
			}
			skipped = append(skipped, c)
		} else {
			validTargets = append(validTargets, c)
		}
	}
	if len(skipped) != 1 || len(validTargets) != 1 {
		t.Fatalf("unexpected split: targets=%+v skipped=%+v", validTargets, skipped)
	}
	// Attempting to force-retire the mismatched orphan must be rejected.
	if err := s.retire(t.Context(), retireConfirm{Targets: candidates}); err == nil {
		t.Fatal("retire allowed moving mismatched orphan")
	}
	// Retiring validTargets while skipping the mismatched orphan must succeed,
	// leave both bad-orphan.exe and bad-orphan.exe.sha256 untouched, and report the skip.
	if err := s.retire(t.Context(), retireConfirm{Targets: validTargets, Skipped: skipped}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(badPath); err != nil {
		t.Fatalf("mismatched orphan exe was moved: %v", err)
	}
	if _, err := os.Stat(sidePath); err != nil {
		t.Fatalf("mismatched orphan sidecar was moved: %v", err)
	}
	if len(s.v.Book.current().Exports) != 3 {
		t.Fatalf("expected stale gone.exe record removed, got %d", len(s.v.Book.current().Exports))
	}
	if s.v.Message == "" || !containsAll(s.v.Message, "跳过", "bad-orphan.exe") {
		t.Fatalf("expected skip notice in studio message, got %q", s.v.Message)
	}
}

func TestStageRetirementVerifyRollback(t *testing.T) {
	d := t.TempDir()
	f := filepath.Join(d, "item.exe")
	if err := os.WriteFile(f, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	movedToTrash := false
	err := stageRetirementChecked(d, d, []string{"item.exe"}, func(string) error {
		return errors.New("tampered during move")
	}, func(p string) (string, error) {
		movedToTrash = true
		return p, nil
	}, func() error { return nil })
	if err == nil || movedToTrash {
		t.Fatalf("expected verification abort before trash, err=%v moved=%v", err, movedToTrash)
	}
	got, err := os.ReadFile(f)
	if err != nil || string(got) != "original" {
		t.Fatalf("expected rollback to restore file, got %q err=%v", got, err)
	}
}

func TestDispatchRetireValidationAndSignatureChange(t *testing.T) {
	s := library(t)
	s.output = t.TempDir()
	p := s.v.Book.current()
	sig0 := outputSignature(s.output, s.v.Book, s.v.Publication, s.catalogStamp)
	orphanA := filepath.Join(s.output, "extra-a.exe")
	sumA := writeTestProductExe(t, orphanA, p.ID, "payloadA")
	if err := os.WriteFile(orphanA+".sha256", []byte(sumA+"  extra-a.exe\n"), 0600); err != nil {
		t.Fatal(err)
	}
	sig1 := outputSignature(s.output, s.v.Book, s.v.Publication, s.catalogStamp)
	if sig0 == sig1 {
		t.Fatal("outputSignature did not change after adding orphan exe")
	}
	// Missing RetireTargets must be rejected at dispatch time.
	if err := s.dispatch(request{Action: "retire", ID: s.catalogStamp, Project: p.ID}); err == nil {
		t.Fatal("dispatch accepted retire without RetireTargets")
	}
	// Corrupting .sha256 must change outputSignature as well.
	if err := os.WriteFile(orphanA+".sha256", []byte("bad-hash  extra-a.exe\n"), 0600); err != nil {
		t.Fatal(err)
	}
	sig2 := outputSignature(s.output, s.v.Book, s.v.Publication, s.catalogStamp)
	if sig1 == sig2 {
		t.Fatal("outputSignature did not change after modifying sidecar checksum")
	}
}

func writeValidBuildDir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	jar := filepath.Join(dir, "app.jar")
	if err := os.WriteFile(jar, []byte("jar-content"), 0600); err != nil {
		t.Fatal(err)
	}
	jarSum, err := release.HashContext(t.Context(), jar)
	if err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Sprintf(`{"Project":{"Version":%q,"Adapt":{"Tool":"jar"}},"Files":[{"Path":"app.jar","Bytes":11,"SHA256":%q}]}`, detect.Version, jarSum)
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestRetireProtectsHTMLReportFromPostConfirmChanges(t *testing.T) {
	s := library(t)
	s.output = t.TempDir()
	p := s.v.Book.current()
	revName := "build-" + p.ID + "-old"
	revDir := filepath.Join(s.output, revName)
	writeValidBuildDir(t, revDir)
	p.Revisions = []revision{{Name: "a"}, {Name: "b"}, {Name: "c"}, {Name: revName}}

	// 1. Codex 1.5.3 reproducer 4: snapshot WITHOUT HTML report, then add HTML report before retire.
	s.v.Orphans = s.scanOrphans()
	if s.retireSnap == nil || len(s.retireSnap.Candidates) != 1 || s.retireSnap.Candidates[0].Report {
		t.Fatalf("unexpected build snapshot without report: %+v", s.retireSnap)
	}
	confirmNoReport, err := confirmFromSnapshot(s.retireSnap, false)
	if err != nil {
		t.Fatal(err)
	}
	reportPath := revDir + ".html"
	if err := os.WriteFile(reportPath, []byte("<html>added-after-confirm</html>"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.retire(t.Context(), confirmNoReport); err == nil {
		t.Fatal("retire succeeded despite newly added HTML report after confirmation")
	}
	if _, err := os.Stat(reportPath); err != nil {
		t.Fatalf("newly added HTML report was moved: %v", err)
	}
	if _, err := os.Stat(revDir); err != nil {
		t.Fatalf("build directory was moved on aborted retire: %v", err)
	}

	// 2. Snapshot WITH HTML report, then modify HTML report content before retire -> must abort.
	s.v.Orphans = s.scanOrphans()
	if s.retireSnap == nil || !s.retireSnap.Candidates[0].Report || s.retireSnap.Candidates[0].ReportDigest == "" {
		t.Fatalf("expected build snapshot to record HTML report digest: %+v", s.retireSnap)
	}
	confirmWithReport, err := confirmFromSnapshot(s.retireSnap, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(reportPath, []byte("<html>modified-after-confirm</html>"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.retire(t.Context(), confirmWithReport); err == nil {
		t.Fatal("retire succeeded despite modified HTML report content")
	}
	if raw, err := os.ReadFile(reportPath); err != nil || string(raw) != "<html>modified-after-confirm</html>" {
		t.Fatalf("modified HTML report was moved or altered: %q %v", raw, err)
	}
}

func TestRetireLargeHistoryUsesCompactServerSnapshotToken(t *testing.T) {
	s := library(t)
	s.output = t.TempDir()
	p := s.v.Book.current()
	// Codex 1.5.3 reproducer 5: 720 export records (> 128 KiB if targets were sent from client).
	exports := make([]artifact, 0, 720)
	for i := range 720 {
		exports = append(exports, artifact{
			Name:   fmt.Sprintf("Project-1.5.4-20261228-%06d-Setup.exe", i),
			Digest: fmt.Sprintf("%064x", i+1),
			Bytes:  1024,
		})
	}
	p.Exports = exports
	s.v.Orphans = s.scanOrphans()
	if s.v.RetireSnapshot == "" || s.retireSnap == nil || len(s.retireSnap.Candidates) != 717 {
		t.Fatalf("expected server snapshot with 717 candidates, got id=%q snap=%v", s.v.RetireSnapshot, s.retireSnap)
	}
	// Verify the client request body carrying only RetireSnapshot is tiny (<< 128 KiB).
	payload, err := json.Marshal(request{
		Action:         "retire",
		ID:             s.catalogStamp,
		Project:        p.ID,
		RetireSnapshot: s.v.RetireSnapshot,
	})
	if err != nil || len(payload) > 1024 {
		t.Fatalf("expected tiny retire request payload, got %d bytes err=%v", len(payload), err)
	}
	// Stale snapshot token must be rejected immediately.
	if err := s.dispatch(request{
		Action:         "retire",
		ID:             s.catalogStamp,
		Project:        p.ID,
		RetireSnapshot: "00000000000000000000000000000000",
	}); err == nil {
		t.Fatal("dispatch accepted stale RetireSnapshot token")
	}
	// Valid server-side snapshot resolves all 717 missing records and cleans them cleanly.
	confirm, err := confirmFromSnapshot(s.retireSnap, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.retire(t.Context(), confirm); err != nil {
		t.Fatal(err)
	}
	if len(s.v.Book.current().Exports) != 3 {
		t.Fatalf("expected 3 retained exports after retiring 717 missing entries, got %d", len(s.v.Book.current().Exports))
	}
}

func TestRetireProtectsLiveCLIPublishedManifest(t *testing.T) {
	s := library(t)
	s.output = t.TempDir()
	p := s.v.Book.current()

	addExport := func(name, version string) artifact {
		full := filepath.Join(s.output, name)
		f, err := os.Create(full)
		if err != nil {
			t.Fatal(err)
		}
		w := zip.NewWriter(f)
		z, _ := w.Create("product.json")
		prod := release.DefaultProduct()
		prod.ID = p.ID
		prod.Version = version
		_ = json.NewEncoder(z).Encode(prod)
		_ = w.Close()
		_ = f.Close()
		sum, err := release.HashContext(t.Context(), full)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full+".sha256", []byte(sum+"  "+name+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		st, _ := os.Stat(full)
		return artifact{Name: name, Digest: sum, Bytes: st.Size()}
	}

	p.Exports = []artifact{
		addExport("v1.4.exe", "1.4.0"),
		addExport("v1.3.exe", "1.3.0"),
		addExport("v1.2.exe", "1.2.0"),
		addExport("v1.1-old.exe", "1.1.0"),
	}
	if err := s.save(s.v.Book); err != nil {
		t.Fatal(err)
	}
	s.loadPublication()
	s.v.Orphans = s.scanOrphans()
	if s.retireSnap == nil || len(s.retireSnap.Candidates) != 1 || s.retireSnap.Candidates[0].Name != "v1.1-old.exe" {
		t.Fatalf("expected v1.1-old.exe as initial retire candidate, got %+v", s.retireSnap)
	}
	staleConfirm, err := confirmFromSnapshot(s.retireSnap, false)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate CLI creating a valid update manifest for v1.1-old.exe while Studio is running!
	key, feed := s.publisherPaths(p.ID)
	if err := os.MkdirAll(filepath.Dir(key), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := update.CreatePublisherKey(key); err != nil {
		t.Fatal(err)
	}
	if _, _, err := update.PublishFeed(t.Context(), key, filepath.Join(s.output, "v1.1-old.exe"), feed, p.ID, p.Exports[3].Digest); err != nil {
		t.Fatal(err)
	}

	// 1. Even WITHOUT clicking refresh, retiring with the stale confirmation MUST abort and preserve v1.1-old.exe!
	if err := s.retire(t.Context(), staleConfirm); err == nil {
		t.Fatal("retire moved a live CLI-published installer!")
	}
	if _, err := os.Stat(filepath.Join(s.output, "v1.1-old.exe")); err != nil {
		t.Fatalf("published installer disappeared: %v", err)
	}
	if s.v.Publication == nil || s.v.Publication.File != "v1.1-old.exe" {
		t.Fatalf("expected retire abort to sync live Publication, got %+v", s.v.Publication)
	}
	if len(s.v.RetireCandidates) != 0 {
		t.Fatalf("published installer still listed in RetireCandidates: %+v", s.v.RetireCandidates)
	}

	// 2. Refresh action must reload publication from disk and protect published installer.
	s.v.Publication = nil
	s.pubStatus = publicationStatus{State: "stale"}
	if err := s.dispatch(request{Action: "refresh", Project: p.ID}); err != nil {
		t.Fatal(err)
	}
	if s.v.Publication == nil || s.v.Publication.File != "v1.1-old.exe" {
		t.Fatalf("refresh did not reload disk update manifest: %+v", s.v.Publication)
	}
	if len(s.v.RetireCandidates) != 0 {
		t.Fatalf("refresh left published installer in retire candidates: %+v", s.v.RetireCandidates)
	}

	// 3. When update manifest exists on disk but CANNOT be verified (e.g. corrupt or wrong key),
	// export retirement MUST pause so a published installer cannot be removed blindly.
	p.Exports = append(p.Exports, addExport("v1.0-oldest.exe", "1.0.0"))
	if err := s.save(s.v.Book); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(feed, []byte(`{"Entry":{"ID":"C2C","File":"v1.0-oldest.exe"},"Signature":"corrupt"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.dispatch(request{Action: "refresh", Project: p.ID}); err != nil {
		t.Fatal(err)
	}
	if s.v.PublicationError == "" {
		t.Fatal("expected PublicationError when feed cannot be verified")
	}
	if _, err := confirmFromSnapshot(s.retireSnap, false); err == nil {
		t.Fatal("confirmFromSnapshot allowed retiring exports while manifest was unverifiable")
	}
	if err := s.retire(t.Context(), retireConfirm{Targets: []retireTarget{{Name: "v1.0-oldest.exe", Kind: "tracked_export"}}}); err == nil {
		t.Fatal("retire proceeded on exports despite unverifiable update manifest")
	}

	// 4. Custom CLI manifest with MISSING Signature field must STILL pause export retirement!
	if err := os.Remove(feed); err != nil {
		t.Fatal(err)
	}
	customFeed := filepath.Join(s.output, "custom-release.json")
	if err := os.WriteFile(customFeed, []byte(`{"Entry":{"ID":"C2C","Version":"1.1.0","File":"v1.1-old.exe"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.dispatch(request{Action: "refresh", Project: p.ID}); err != nil {
		t.Fatal(err)
	}
	if s.v.PublicationError == "" {
		t.Fatal("expected PublicationError when custom CLI manifest omits Signature")
	}
	if err := s.retire(t.Context(), retireConfirm{Targets: []retireTarget{{Name: "v1.1-old.exe", Kind: "tracked_export"}}}); err == nil {
		t.Fatal("retire proceeded on exports despite unsigned custom manifest")
	}
	// 4b. Truncated custom JSON manifest (tail OR head-only), wrong-type Signature,
	// oversized (> 64 KiB), and unreadable (chmod 000) custom manifests must ALL pause export retirement!
	for _, badBody := range []string{
		`{"Entry":{"ID":"C2C","Version":"1.1.0","File":"v1.1-old.exe"`,
		`{"Entry":{"ID":"C2C","Version":"1.1.0","File":"v1.1-old.exe"},"Signature":12345}`,
		`{"Entry":{`,
		`{`,
		``,
	} {
		if err := os.WriteFile(customFeed, []byte(badBody), 0600); err != nil {
			t.Fatal(err)
		}
		if err := s.dispatch(request{Action: "refresh", Project: p.ID}); err != nil {
			t.Fatal(err)
		}
		if s.v.PublicationError == "" {
			t.Fatalf("expected PublicationError for malformed custom manifest: %q", badBody)
		}
		if err := s.retire(t.Context(), retireConfirm{Targets: []retireTarget{{Name: "v1.1-old.exe", Kind: "tracked_export"}}}); err == nil {
			t.Fatalf("retire proceeded on exports despite malformed custom manifest: %q", badBody)
		}
	}

	// 4c. Oversized (> 64 KiB) custom manifest must pause export retirement!
	oversized := `{"Entry":{"ID":"C2C","Version":"1.1.0","File":"v1.1-old.exe"},"Pad":"` + strings.Repeat("x", 70000) + `"}`
	if err := os.WriteFile(customFeed, []byte(oversized), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.dispatch(request{Action: "refresh", Project: p.ID}); err != nil {
		t.Fatal(err)
	}
	if s.v.PublicationError == "" {
		t.Fatal("expected PublicationError for oversized >64KiB custom manifest")
	}
	if err := s.retire(t.Context(), retireConfirm{Targets: []retireTarget{{Name: "v1.1-old.exe", Kind: "tracked_export"}}}); err == nil {
		t.Fatal("retire proceeded on exports despite oversized custom manifest")
	}

	// 4d. Unreadable (chmod 000) custom manifest must pause export retirement!
	if err := os.WriteFile(customFeed, []byte(`{"Entry":{"ID":"C2C","Version":"1.1.0","File":"v1.1-old.exe"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(customFeed, 0000); err != nil {
		t.Fatal(err)
	}
	if err := s.dispatch(request{Action: "refresh", Project: p.ID}); err != nil {
		_ = os.Chmod(customFeed, 0600)
		t.Fatal(err)
	}
	unreadableErr := s.v.PublicationError
	retireUnreadableErr := s.retire(t.Context(), retireConfirm{Targets: []retireTarget{{Name: "v1.1-old.exe", Kind: "tracked_export"}}})
	_ = os.Chmod(customFeed, 0600)
	if unreadableErr == "" {
		t.Fatal("expected PublicationError for unreadable custom manifest")
	}
	if retireUnreadableErr == nil {
		t.Fatal("retire proceeded on exports despite unreadable custom manifest")
	}

	// 4e. Previously recognized custom manifest truncated to head-only must remain tracked
	// in known-manifests.json and keep both PublicationError and file protection active!
	if err := os.Remove(customFeed); err != nil {
		t.Fatal(err)
	}
	if _, _, err := update.PublishFeed(t.Context(), key, filepath.Join(s.output, "v1.1-old.exe"), customFeed, p.ID, p.Exports[3].Digest); err != nil {
		t.Fatal(err)
	}
	if err := s.dispatch(request{Action: "refresh", Project: p.ID}); err != nil {
		t.Fatal(err)
	}
	if s.v.Publication == nil || s.v.Publication.File != "v1.1-old.exe" {
		t.Fatalf("expected valid custom manifest to be recognized, got %+v", s.v.Publication)
	}
	if err := os.WriteFile(customFeed, []byte(`{"Entry":`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.dispatch(request{Action: "refresh", Project: p.ID}); err != nil {
		t.Fatal(err)
	}
	if s.v.PublicationError == "" || !s.pubStatus.protects(s.output, "v1.1-old.exe") {
		t.Fatalf("expected known custom manifest protection to survive head truncation: err=%q protected=%v", s.v.PublicationError, s.pubStatus.Protected)
	}
	if err := os.Remove(customFeed); err != nil {
		t.Fatal(err)
	}

	// 4f. Another project's valid update manifest must NOT block this project's export checks!
	otherFeed := filepath.Join(s.output, "other-project.json")
	if err := os.WriteFile(otherFeed, []byte(`{"Entry":{"ID":"p-9999999999999999","Version":"1.0.0","File":"Other.exe"},"Signature":"abc"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.dispatch(request{Action: "refresh", Project: p.ID}); err != nil {
		t.Fatal(err)
	}
	if s.v.PublicationError != "" {
		t.Fatalf("another project's manifest falsely blocked current project: %q", s.v.PublicationError)
	}
	if err := os.Remove(otherFeed); err != nil {
		t.Fatal(err)
	}

	// 4g. Codex v1.5.6 crash reproducer: corrupt / "null" known-manifests.json must NEVER panic,
	// must allow Studio refresh/startup normally, preserve the corrupt file, and pause export retirement!
	kmPath := knownManifestsPath(s.home)
	if err := os.MkdirAll(filepath.Dir(kmPath), 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := update.PublishFeed(t.Context(), key, filepath.Join(s.output, "v1.1-old.exe"), feed, p.ID, p.Exports[3].Digest); err != nil {
		t.Fatal(err)
	}
	for _, corruptBody := range []string{"null\n", "{broken", "[]"} {
		if err := os.WriteFile(kmPath, []byte(corruptBody), 0600); err != nil {
			t.Fatal(err)
		}
		if err := s.dispatch(request{Action: "refresh", Project: p.ID}); err != nil {
			t.Fatalf("refresh failed on corrupt known-manifests.json (%q): %v", corruptBody, err)
		}
		if s.v.PublicationError == "" {
			t.Fatalf("expected PublicationError for corrupt known-manifests.json (%q)", corruptBody)
		}
		if err := s.retire(t.Context(), retireConfirm{Targets: []retireTarget{{Name: "v1.0-oldest.exe", Kind: "tracked_export"}}}); err == nil {
			t.Fatalf("retire proceeded despite corrupt known-manifests.json (%q)", corruptBody)
		}
		// Corrupt file must be preserved untouched (not silently overwritten).
		if got, err := os.ReadFile(kmPath); err != nil || string(got) != corruptBody {
			t.Fatalf("corrupt known-manifests.json was overwritten: got %q err=%v", got, err)
		}
	}
	if err := os.Remove(kmPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(feed); err != nil {
		t.Fatal(err)
	}

	// 5. Case-mismatched filename in signed manifest must protect disk file on case-insensitive OS / same inode!
	mixedName := "CaseMixed-1.1.0.exe"
	p.Exports = append(p.Exports, addExport(mixedName, "1.1.0"))
	if err := s.save(s.v.Book); err != nil {
		t.Fatal(err)
	}
	// Publish via lowercased filename path (resolves to same file on macOS APFS).
	lowerPath := filepath.Join(s.output, "casemixed-1.1.0.exe")
	if _, err := os.Stat(lowerPath); err == nil {
		if _, _, err := update.PublishFeed(t.Context(), key, lowerPath, feed, p.ID, p.Exports[len(p.Exports)-1].Digest); err != nil {
			t.Fatal(err)
		}
		if err := s.dispatch(request{Action: "refresh", Project: p.ID}); err != nil {
			t.Fatal(err)
		}
		for _, c := range s.v.RetireCandidates {
			if c.Name == mixedName {
				t.Fatalf("case-mismatched published installer %s was listed as retire candidate: %+v", mixedName, c)
			}
		}
		if err := s.retire(t.Context(), retireConfirm{Targets: []retireTarget{{Name: mixedName, Kind: "tracked_export"}}}); err == nil {
			t.Fatalf("retire did not protect case-mismatched published installer %s", mixedName)
		}
	}
}

func TestOutputSignatureDetectsBuildFileMutation(t *testing.T) {
	s := library(t)
	s.output = t.TempDir()
	p := s.v.Book.current()

	buildDir := filepath.Join(s.output, "build-"+p.ID+"-20261229-120000")
	writeValidBuildDir(t, buildDir)
	origJar, err := os.ReadFile(filepath.Join(buildDir, "app.jar"))
	if err != nil {
		t.Fatal(err)
	}

	s.loadPublication()
	orphans0 := s.scanOrphans()
	if len(orphans0) != 1 || orphans0[0].Checksum != "valid" {
		t.Fatalf("expected valid build orphan, got %+v", orphans0)
	}
	sig0 := s.orphanSig

	// Tamper app.jar in place (same byte length to test mtime/ctime/inode sensitivity!)
	tampered := []byte("TAMPERED-11")
	if len(tampered) != len(origJar) {
		t.Fatalf("test fixture length mismatch: %d vs %d", len(tampered), len(origJar))
	}
	jarPath := filepath.Join(buildDir, "app.jar")
	if err := os.WriteFile(jarPath, tampered, 0600); err != nil {
		t.Fatal(err)
	}
	// Advance mtime explicitly so Windows NTFS 15.6ms timer granularity does not mask same-tick writes.
	t1 := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(jarPath, t1, t1); err != nil {
		t.Fatal(err)
	}
	sig1 := outputSignatureFor(s.home, s.output, s.v.Book, s.pubStatus, s.catalogStamp)
	if sig1 == sig0 {
		t.Fatal("outputSignatureFor failed to detect app.jar modification inside build dir")
	}
	orphans1 := s.scanOrphans()
	if len(orphans1) != 1 || orphans1[0].Checksum != "invalid" {
		t.Fatalf("expected invalid build orphan after tampering app.jar, got %+v", orphans1)
	}

	// Restore original app.jar and ensure polling signature changes again and flips back to valid!
	if err := os.WriteFile(jarPath, origJar, 0600); err != nil {
		t.Fatal(err)
	}
	t2 := t1.Add(2 * time.Second)
	if err := os.Chtimes(jarPath, t2, t2); err != nil {
		t.Fatal(err)
	}
	sig2 := outputSignatureFor(s.home, s.output, s.v.Book, s.pubStatus, s.catalogStamp)
	if sig2 == sig1 {
		t.Fatal("outputSignatureFor failed to detect restoring app.jar inside build dir")
	}
	orphans2 := s.scanOrphans()
	if len(orphans2) != 1 || orphans2[0].Checksum != "valid" {
		t.Fatalf("expected valid build orphan after restoring app.jar, got %+v", orphans2)
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !containsStr(s, sub) {
			return false
		}
	}
	return true
}

func containsStr(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexStr(s, sub) >= 0)
}

func indexStr(s, sub string) int {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
