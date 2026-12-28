package main

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"project2app/internal/detect"
	"project2app/internal/release"
	"testing"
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
