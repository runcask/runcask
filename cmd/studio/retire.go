package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runcask/internal/build"
	"runcask/internal/release"
	"slices"
	"sort"
	"strings"
)

type orphan struct {
	Name, Kind       string
	Bytes            int64
	Digest, Checksum string
	SideDigest       string `json:",omitempty"`
	Report           bool   `json:",omitempty"`
	ReportDigest     string `json:",omitempty"`
	Error            string `json:",omitempty"`
}

type retireTarget struct {
	Name, Kind       string
	Bytes            int64
	Digest, Checksum string
	SideDigest       string `json:",omitempty"`
	Report           bool   `json:",omitempty"`
	ReportDigest     string `json:",omitempty"`
	Missing          bool
	Error            string `json:",omitempty"`
}

type retireSnapshot struct {
	ID         string
	Project    string
	Stamp      string
	PubState   string
	PubErr     string
	Candidates []retireTarget
}

type retireConfirm struct {
	Targets    []retireTarget
	Skipped    []retireTarget
	Unverified bool
	PubState   string
}

func isExportTarget(kind string) bool {
	return kind == "tracked_export" || kind == "orphan_export"
}

func (t retireTarget) key() string { return t.Kind + ":" + t.Name }

func (t retireTarget) sameSnapshot(other retireTarget) bool {
	return t.Name == other.Name &&
		t.Kind == other.Kind &&
		t.Bytes == other.Bytes &&
		t.Digest == other.Digest &&
		t.Checksum == other.Checksum &&
		t.SideDigest == other.SideDigest &&
		t.Report == other.Report &&
		t.ReportDigest == other.ReportDigest &&
		t.Missing == other.Missing
}

func newRetireSnapshot(project, stamp string, pub publicationStatus, candidates []retireTarget) *retireSnapshot {
	if len(candidates) == 0 {
		return nil
	}
	h := sha256.New()
	pubErr := ""
	if pub.Err != nil {
		pubErr = pub.Err.Error()
	}
	h.Write([]byte(project + "\x00" + stamp + "\x00" + pub.State + "\x00" + pubErr + "\x00"))
	for _, c := range candidates {
		fmt.Fprintf(h, "%s\x00%s\x00%d\x00%s\x00%s\x00%s\x00%t\x00%s\x00%t\n",
			c.Kind, c.Name, c.Bytes, c.Digest, c.Checksum, c.SideDigest, c.Report, c.ReportDigest, c.Missing)
	}
	return &retireSnapshot{
		ID:         hex.EncodeToString(h.Sum(nil))[:32],
		Project:    project,
		Stamp:      stamp,
		PubState:   pub.State,
		PubErr:     pubErr,
		Candidates: slices.Clone(candidates),
	}
}

func confirmFromSnapshot(snap *retireSnapshot, includeUnverified bool) (retireConfirm, error) {
	if snap == nil || len(snap.Candidates) == 0 {
		return retireConfirm{}, errors.New("当前没有可整理的旧版本")
	}
	var confirm retireConfirm
	confirm.Unverified = includeUnverified
	confirm.PubState = snap.PubState
	unverifiedCount := 0
	invalidCount := 0
	hasExport := false
	for _, c := range snap.Candidates {
		if (c.Kind == "orphan_export" || c.Kind == "orphan_build") && (c.Checksum == "mismatch" || c.Checksum == "invalid") {
			invalidCount++
			confirm.Skipped = append(confirm.Skipped, c)
			continue
		}
		if c.Kind == "orphan_export" && c.Checksum == "missing" {
			unverifiedCount++
			if includeUnverified {
				confirm.Targets = append(confirm.Targets, c)
				hasExport = true
			} else {
				confirm.Skipped = append(confirm.Skipped, c)
			}
			continue
		}
		if isExportTarget(c.Kind) {
			hasExport = true
		}
		confirm.Targets = append(confirm.Targets, c)
	}
	if snap.PubErr != "" && hasExport {
		return retireConfirm{}, errors.New(snap.PubErr)
	}
	if len(confirm.Targets) == 0 {
		if unverifiedCount > 0 && !includeUnverified {
			return retireConfirm{}, errors.New("未登记安装包缺少 .sha256 校验文件，请先单独确认后再清理")
		}
		if invalidCount > 0 {
			return retireConfirm{}, errors.New("未登记产物校验异常，已阻止自动清理，请人工核查")
		}
		return retireConfirm{}, errors.New("没有可整理的旧版本")
	}
	return confirm, nil
}

func inspectBuildReport(ctx context.Context, buildDir string) (bool, string) {
	report := buildDir + ".html"
	st, err := os.Lstat(report)
	if os.IsNotExist(err) {
		return false, ""
	}
	if err != nil || !st.Mode().IsRegular() {
		return false, "non-regular"
	}
	sum, err := release.HashContext(ctx, report)
	if err != nil {
		return false, "unreadable"
	}
	return true, sum
}

func hashSmallFile(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func (s *studio) applyRetireSnapshotLocked(orphans []orphan, candidates []retireTarget, sig string) {
	s.v.Orphans = orphans
	s.v.RetireCandidates = candidates
	projectID := ""
	if p := s.v.Book.current(); p != nil {
		projectID = p.ID
	}
	s.retireSnap = newRetireSnapshot(projectID, s.catalogStamp, s.pubStatus, candidates)
	if s.retireSnap != nil {
		s.v.RetireSnapshot = s.retireSnap.ID
	} else {
		s.v.RetireSnapshot = ""
	}
	s.orphanSig = sig
}

func (s *studio) scanOrphans() []orphan {
	orphans, candidates := buildRetireSnapshotStatus(context.Background(), s.output, s.v.Book, s.pubStatus)
	sig := outputSignatureFor(s.home, s.output, s.v.Book, s.pubStatus, s.catalogStamp)
	s.applyRetireSnapshotLocked(orphans, candidates, sig)
	return orphans
}

func findOrphans(output string, book catalog, pub *publication) []orphan {
	return findOrphansContext(context.Background(), output, book, pubStatusFromPub(pub))
}

func findOrphansContext(ctx context.Context, output string, book catalog, pub publicationStatus) []orphan {
	p := book.current()
	if p == nil || output == "" {
		return nil
	}
	entries, err := os.ReadDir(output)
	if err != nil {
		return nil
	}
	trackedExports := map[string]bool{}
	for _, proj := range book.Projects {
		for _, item := range proj.Exports {
			trackedExports[item.Name] = true
		}
	}
	if pub.Pub != nil && pub.Pub.File != "" {
		trackedExports[pub.Pub.File] = true
	}
	for name := range pub.Protected {
		trackedExports[name] = true
	}
	trackedRevs := map[string]bool{}
	if p.Build != "" {
		trackedRevs[p.Build] = true
	}
	for _, r := range p.Revisions {
		trackedRevs[r.Name] = true
	}
	prefix := "build-" + p.ID + "-"
	var out []orphan
	for _, entry := range entries {
		if ctx.Err() != nil {
			return nil
		}
		name := entry.Name()
		full := filepath.Join(output, name)
		st, err := os.Lstat(full)
		if err != nil {
			continue
		}
		if st.IsDir() && strings.HasPrefix(name, prefix) && !trackedRevs[name] {
			if _, err := build.ProjectAt(full); err == nil {
				digest, _ := release.HashContext(ctx, filepath.Join(full, "manifest.json"))
				hasReport, reportDigest := inspectBuildReport(ctx, full)
				item := orphan{
					Name:         name,
					Kind:         "build",
					Digest:       digest,
					Checksum:     "valid",
					Report:       hasReport,
					ReportDigest: reportDigest,
				}
				if err := build.VerifyContext(ctx, full); err != nil {
					item.Checksum = "invalid"
					item.Error = "构建目录文件校验未通过"
				}
				out = append(out, item)
			}
			continue
		}
		isWinExport := strings.EqualFold(filepath.Ext(name), ".exe")
		isMacExport := strings.HasSuffix(strings.ToLower(name), "-macos.zip")
		if st.Mode().IsRegular() && (isWinExport || isMacExport) && !trackedExports[name] && !pub.protects(output, name) {
			var (
				prod release.Product
				err  error
			)
			if isMacExport {
				prod, err = release.MacOSPackageProduct(full)
			} else {
				prod, err = release.PackageProduct(full)
			}
			if err == nil && prod.ID == p.ID {
				item := orphan{Name: name, Kind: "export", Bytes: st.Size()}
				sum, err := release.HashContext(ctx, full)
				if err != nil {
					item.Checksum = "invalid"
					item.Error = "无法读取安装包内容"
					out = append(out, item)
					continue
				}
				item.Digest = sum
				side := full + ".sha256"
				info, err := os.Lstat(side)
				if os.IsNotExist(err) {
					item.Checksum = "missing"
					item.Error = "缺少配套 .sha256 校验文件"
				} else if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
					item.Checksum = "invalid"
					item.Error = "校验文件格式或类型异常"
				} else if raw, err := os.ReadFile(side); err != nil {
					item.Checksum = "invalid"
					item.Error = "无法读取校验文件"
				} else {
					sideSum := sha256.Sum256(raw)
					item.SideDigest = hex.EncodeToString(sideSum[:])
					if strings.TrimRight(string(raw), "\r\n") != sum+"  "+name {
						item.Checksum = "mismatch"
						item.Error = "校验文件 .sha256 与安装包内容不匹配"
					} else {
						item.Checksum = "valid"
					}
				}
				out = append(out, item)
			}
		}
	}
	return out
}

func buildRetireSnapshot(ctx context.Context, output string, book catalog, pub *publication) ([]orphan, []retireTarget) {
	return buildRetireSnapshotStatus(ctx, output, book, pubStatusFromPub(pub))
}

func buildRetireSnapshotStatus(ctx context.Context, output string, book catalog, pub publicationStatus) ([]orphan, []retireTarget) {
	p := book.current()
	if p == nil {
		return nil, nil
	}
	var targets []retireTarget
	for n, v := range p.Exports {
		if n < 3 || pub.protects(output, v.Name) {
			continue
		}
		t := retireTarget{Name: v.Name, Kind: "tracked_export", Bytes: v.Bytes, Digest: v.Digest}
		full := filepath.Join(output, v.Name)
		if _, err := os.Lstat(full); os.IsNotExist(err) {
			t.Missing = true
		} else {
			side := full + ".sha256"
			if info, err := os.Lstat(side); os.IsNotExist(err) {
				t.Checksum = "missing"
			} else if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
				t.Checksum = "invalid"
				t.Error = "校验文件格式或类型异常"
			} else if sideSum, err := hashSmallFile(side); err != nil {
				t.Checksum = "invalid"
				t.Error = "无法读取校验文件"
			} else {
				t.Checksum = "present"
				t.SideDigest = sideSum
			}
		}
		targets = append(targets, t)
	}
	for n, v := range p.Revisions {
		if n < 3 || v.Name == p.Build {
			continue
		}
		t := retireTarget{Name: v.Name, Kind: "tracked_build"}
		dir := filepath.Join(output, v.Name)
		if _, err := os.Lstat(dir); os.IsNotExist(err) {
			t.Missing = true
		} else {
			t.Digest, _ = release.HashContext(ctx, filepath.Join(dir, "manifest.json"))
			t.Report, t.ReportDigest = inspectBuildReport(ctx, dir)
		}
		targets = append(targets, t)
	}
	orphans := findOrphansContext(ctx, output, book, pub)
	for _, item := range orphans {
		kind := "orphan_" + item.Kind
		targets = append(targets, retireTarget{
			Name:         item.Name,
			Kind:         kind,
			Bytes:        item.Bytes,
			Digest:       item.Digest,
			Checksum:     item.Checksum,
			SideDigest:   item.SideDigest,
			Report:       item.Report,
			ReportDigest: item.ReportDigest,
			Error:        item.Error,
		})
	}
	return orphans, targets
}

// outputSignature computes a lightweight metadata fingerprint of the output directory
// (including all files inside project build directories and publisher key metadata)
// so polling requests re-verify builds, orphans, and manifests whenever anything changes.
func outputSignature(output string, book catalog, pub *publication, stamp string) string {
	return outputSignatureFor("", output, book, pubStatusFromPub(pub), stamp)
}

func outputSignatureFor(home, output string, book catalog, pub publicationStatus, stamp string) string {
	p := book.current()
	if p == nil || output == "" {
		return ""
	}
	h := sha256.New()
	h.Write([]byte(p.ID + "\x00" + stamp + "\x00" + p.Build + "\x00" + pub.State + "\x00"))
	if pub.Pub != nil {
		h.Write([]byte(pub.Pub.File + "\x00"))
	}
	if home != "" {
		key := filepath.Join(home, "studio", "publisher-keys", p.ID+".key")
		if kst, err := os.Lstat(key); err == nil {
			h.Write([]byte("key:"))
			writeStatMeta(h, kst)
		} else {
			h.Write([]byte("key:absent\n"))
		}
		km := knownManifestsPath(home)
		if kmst, err := os.Lstat(km); err == nil {
			h.Write([]byte("known:"))
			writeStatMeta(h, kmst)
		} else {
			h.Write([]byte("known:absent\n"))
		}
	}
	entries, err := os.ReadDir(output)
	if err != nil {
		h.Write([]byte("err:" + err.Error()))
		return hex.EncodeToString(h.Sum(nil))
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	prefix := "build-" + p.ID + "-"
	for _, name := range names {
		full := filepath.Join(output, name)
		st, err := os.Lstat(full)
		if err != nil {
			continue
		}
		h.Write([]byte(name))
		h.Write([]byte{0})
		writeStatMeta(h, st)
		if st.IsDir() && strings.HasPrefix(name, prefix) {
			_ = filepath.WalkDir(full, func(path string, d fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					h.Write([]byte("berr:" + path + ":" + walkErr.Error() + "\n"))
					return nil
				}
				if path == full {
					return nil
				}
				rel, err := filepath.Rel(full, path)
				if err != nil {
					return nil
				}
				info, err := os.Lstat(path)
				if err != nil {
					h.Write([]byte("bmiss:" + rel + "\n"))
					return nil
				}
				h.Write([]byte("b:" + filepath.ToSlash(rel) + "\x00"))
				writeStatMeta(h, info)
				return nil
			})
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *studio) retire(ctx context.Context, confirm retireConfirm) error {
	s.Lock()
	book := s.v.Book.copy()
	stamp := s.catalogStamp
	s.Unlock()
	p := book.current()
	if p == nil {
		return errors.New("当前没有可用项目")
	}
	if len(confirm.Targets) == 0 {
		return errors.New("请先核对待清理文件列表后再确认整理")
	}
	targetMap := make(map[string]retireTarget, len(confirm.Targets))
	confirmedMap := make(map[string]retireTarget, len(confirm.Targets)+len(confirm.Skipped))
	hasExportTargets := false
	for _, t := range confirm.Targets {
		k := t.key()
		if t.Name == "" || t.Kind == "" || confirmedMap[k].Name != "" {
			return errors.New("待清理文件列表格式异常，请重新核对")
		}
		if isExportTarget(t.Kind) {
			hasExportTargets = true
		}
		if t.Kind == "orphan_export" || t.Kind == "orphan_build" {
			if t.Checksum == "mismatch" || t.Checksum == "invalid" {
				return fmt.Errorf("未登记产物 %s 校验异常，已阻止自动清理，请人工核查", t.Name)
			}
			if t.Kind == "orphan_export" && t.Checksum == "missing" && !confirm.Unverified {
				return fmt.Errorf("未登记安装包 %s 缺少 .sha256 校验文件，请先单独确认", t.Name)
			}
			if t.Kind == "orphan_export" && t.Checksum != "valid" && t.Checksum != "missing" {
				return errors.New("未登记安装包校验状态异常，请重新核对")
			}
		}
		targetMap[k] = t
		confirmedMap[k] = t
	}
	var skippedInvalid []string
	for _, t := range confirm.Skipped {
		k := t.key()
		if t.Name == "" || t.Kind == "" || confirmedMap[k].Name != "" {
			return errors.New("待清理文件列表格式异常，请重新核对")
		}
		confirmedMap[k] = t
		if (t.Kind == "orphan_export" || t.Kind == "orphan_build") && (t.Checksum == "mismatch" || t.Checksum == "invalid") {
			skippedInvalid = append(skippedInvalid, t.Name)
		}
	}
	if st, e := os.Lstat(s.output); !os.IsNotExist(e) && (e != nil || !st.IsDir()) {
		return errors.New("请检查输出目录")
	}
	// Always re-read and verify on-disk publication manifests before scanning or moving anything.
	livePub := inspectPublication(s.home, s.output, p.ID)
	liveOrphans, liveCandidates := buildRetireSnapshotStatus(ctx, s.output, book, livePub)
	if err := ctx.Err(); err != nil {
		return err
	}
	syncChanged := func() {
		sig := outputSignatureFor(s.home, s.output, book, livePub, stamp)
		s.Lock()
		if s.catalogStamp == stamp && s.v.Book.Active == book.Active {
			s.applyPublicationLocked(livePub)
			s.applyRetireSnapshotLocked(liveOrphans, liveCandidates, sig)
		}
		s.Unlock()
	}
	if livePub.Err != nil && hasExportTargets {
		syncChanged()
		return livePub.Err
	}
	if confirm.PubState != "" && livePub.State != confirm.PubState {
		syncChanged()
		return errors.New("更新清单已发生变化，已中止清理。请重新核对列表后再确认")
	}
	for _, t := range confirm.Targets {
		if isExportTarget(t.Kind) && livePub.protects(s.output, t.Name) {
			syncChanged()
			return fmt.Errorf("安装包 %s 正在被更新清单引用，已中止清理。请重新核对列表后再确认", t.Name)
		}
	}
	liveMap := make(map[string]retireTarget, len(liveCandidates))
	for _, c := range liveCandidates {
		liveMap[c.key()] = c
	}
	if len(liveMap) != len(confirmedMap) {
		syncChanged()
		return errors.New("输出目录中的待清理文件已发生变化（发现新增或缺失文件），已中止清理。请重新核对列表后再确认")
	}
	for k, expected := range confirmedMap {
		actual, ok := liveMap[k]
		if !ok || !expected.sameSnapshot(actual) {
			syncChanged()
			return fmt.Errorf("待清理产物 %s（或配套报告/校验文件）在确认后发生变动，已中止清理。请重新核对后再确认", expected.Name)
		}
	}

	var files []string
	verifyExports := map[string]string{}
	verifySidecars := map[string]struct{ digest, sideDigest string }{}
	verifyBuilds := map[string]string{}
	verifyReports := map[string]string{}
	missing := 0

	exports := slices.Clone(p.Exports[:0])
	for n, v := range p.Exports {
		if n < 3 || livePub.protects(s.output, v.Name) {
			exports = append(exports, v)
			continue
		}
		target, chosen := targetMap["tracked_export:"+v.Name]
		if !chosen {
			exports = append(exports, v)
			continue
		}
		if _, e := p.exported(v.Name); e != nil {
			return e
		}
		if _, e := os.Lstat(filepath.Join(s.output, v.Name)); os.IsNotExist(e) {
			if !target.Missing {
				syncChanged()
				return fmt.Errorf("待清理产物 %s 状态已变化，请重新核对", v.Name)
			}
			missing++
			continue
		}
		if target.Missing {
			syncChanged()
			return fmt.Errorf("待清理产物 %s 状态已变化，请重新核对", v.Name)
		}
		e := checkExport(ctx, s.output, v)
		if e != nil && !errors.Is(e, missingSide) {
			return e
		}
		if errors.Is(e, missingSide) && target.Checksum != "missing" {
			syncChanged()
			return fmt.Errorf("待清理产物 %s 的校验文件状态已变化，请重新核对", v.Name)
		}
		if e == nil && target.Checksum != "present" {
			syncChanged()
			return fmt.Errorf("待清理产物 %s 的校验文件状态已变化，请重新核对", v.Name)
		}
		files = append(files, v.Name)
		verifyExports[v.Name] = v.Digest
		if e == nil {
			files = append(files, v.Name+".sha256")
			verifySidecars[v.Name] = struct{ digest, sideDigest string }{v.Digest, target.SideDigest}
		}
	}
	var revisions []revision
	for n, v := range p.Revisions {
		if n < 3 || v.Name == p.Build {
			revisions = append(revisions, v)
			continue
		}
		target, chosen := targetMap["tracked_build:"+v.Name]
		if !chosen {
			revisions = append(revisions, v)
			continue
		}
		if filepath.Base(v.Name) != v.Name || !strings.HasPrefix(v.Name, "build-"+p.ID+"-") {
			return errors.New("构建路径异常")
		}
		dir := filepath.Join(s.output, v.Name)
		if st, e := os.Lstat(dir); os.IsNotExist(e) {
			if !target.Missing {
				syncChanged()
				return fmt.Errorf("待清理构建 %s 状态已变化，请重新核对", v.Name)
			}
			missing++
			continue
		} else if e != nil || !st.IsDir() {
			return errors.New("请检查旧构建目录")
		}
		if target.Missing {
			syncChanged()
			return fmt.Errorf("待清理构建 %s 状态已变化，请重新核对", v.Name)
		}
		if e := build.VerifyContext(ctx, dir); e != nil {
			return e
		}
		files = append(files, v.Name)
		verifyBuilds[v.Name] = target.Digest
		if target.Report {
			files = append(files, v.Name+".html")
			verifyReports[v.Name+".html"] = target.ReportDigest
		}
	}
	for _, item := range liveOrphans {
		if err := ctx.Err(); err != nil {
			return err
		}
		kind := "orphan_" + item.Kind
		target, chosen := targetMap[kind+":"+item.Name]
		if !chosen {
			continue
		}
		if item.Kind == "build" {
			if item.Checksum != "valid" {
				return fmt.Errorf("未登记构建 %s 校验异常，已阻止清理", item.Name)
			}
			files = append(files, item.Name)
			verifyBuilds[item.Name] = target.Digest
			if target.Report {
				files = append(files, item.Name+".html")
				verifyReports[item.Name+".html"] = target.ReportDigest
			}
			continue
		}
		if item.Kind == "export" {
			if item.Checksum != "valid" && !(item.Checksum == "missing" && confirm.Unverified) {
				return fmt.Errorf("未登记安装包 %s 校验未通过或未单独确认，已阻止清理", item.Name)
			}
			files = append(files, item.Name)
			verifyExports[item.Name] = target.Digest
			if item.Checksum == "valid" {
				files = append(files, item.Name+".sha256")
				verifySidecars[item.Name] = struct{ digest, sideDigest string }{target.Digest, target.SideDigest}
			}
		}
	}
	if len(files) == 0 && missing == 0 {
		return errors.New("没有可整理的旧版本")
	}
	p.Exports = exports
	p.Revisions = revisions
	if e := ctx.Err(); e != nil {
		return e
	}
	verifyStaged := func(dst string) error {
		if len(verifyExports) > 0 {
			afterPub := inspectPublication(s.home, s.output, p.ID)
			if afterPub.Err != nil {
				return afterPub.Err
			}
			if afterPub.State != livePub.State {
				return errors.New("更新清单在移动瞬间发生变化，已中止并复原")
			}
			for name := range verifyExports {
				if afterPub.protects(dst, name) || afterPub.protects(s.output, name) {
					return fmt.Errorf("安装包 %s 在移动瞬间被更新清单引用，已中止并复原", name)
				}
			}
		}
		for name, wantDigest := range verifyExports {
			staged := filepath.Join(dst, name)
			st, err := os.Lstat(staged)
			if err != nil || !st.Mode().IsRegular() {
				return fmt.Errorf("暂存文件 %s 异常，已中止并复原", name)
			}
			sum, err := release.HashContext(ctx, staged)
			if err != nil || sum != wantDigest {
				return fmt.Errorf("待清理安装包 %s 内容在移动瞬间发生变化，已中止并复原", name)
			}
			if wantSide, ok := verifySidecars[name]; ok {
				sidePath := staged + ".sha256"
				raw, err := os.ReadFile(sidePath)
				if err != nil || strings.TrimRight(string(raw), "\r\n") != wantSide.digest+"  "+name {
					return fmt.Errorf("待清理校验文件 %s.sha256 在移动瞬间发生变化，已中止并复原", name)
				}
				if wantSide.sideDigest != "" {
					actualSideSum := sha256.Sum256(raw)
					if hex.EncodeToString(actualSideSum[:]) != wantSide.sideDigest {
						return fmt.Errorf("待清理校验文件 %s.sha256 内容在移动瞬间发生变化，已中止并复原", name)
					}
				}
			}
		}
		for name, wantManifest := range verifyBuilds {
			stagedDir := filepath.Join(dst, name)
			sum, err := release.HashContext(ctx, filepath.Join(stagedDir, "manifest.json"))
			if err != nil || sum != wantManifest {
				return fmt.Errorf("待清理构建 %s 清单在移动瞬间发生变化，已中止并复原", name)
			}
			if err := build.VerifyContext(ctx, stagedDir); err != nil {
				return fmt.Errorf("待清理构建 %s 目录内容在移动瞬间发生变化，已中止并复原", name)
			}
		}
		for name, wantReport := range verifyReports {
			staged := filepath.Join(dst, name)
			st, err := os.Lstat(staged)
			if err != nil || !st.Mode().IsRegular() {
				return fmt.Errorf("待清理报告 %s 异常，已中止并复原", name)
			}
			sum, err := release.HashContext(ctx, staged)
			if err != nil || sum != wantReport {
				return fmt.Errorf("待清理报告 %s 内容在移动瞬间发生变化，已中止并复原", name)
			}
		}
		return nil
	}
	prevBook := s.v.Book.copy()
	if e := stageRetirementFlow(s.output, s.output, files, verifyStaged, func(dir string) (string, error) {
		return s.trashFolder(ctx, dir)
	}, trashMoveIsReversible, func() error {
		s.Lock()
		defer s.Unlock()
		if err := s.save(book); err != nil {
			return err
		}
		s.v.Book = book
		s.v.ExportChecks = nil
		s.loadPublication()
		s.v.Orphans = s.scanOrphans()
		msg := fmt.Sprintf("已移入%s %d 个文件或目录，移除 %d 条已缺失记录。", trashLabel, len(files), missing)
		if len(skippedInvalid) > 0 {
			msg += fmt.Sprintf("已跳过 %d 个校验异常的未登记产物（%s），请人工核查。", len(skippedInvalid), strings.Join(skippedInvalid, "、"))
		}
		msg += "源码、数据和备份保留。"
		s.noteLocked(msg)
		return nil
	}, func() error {
		s.Lock()
		defer s.Unlock()
		err := s.save(prevBook)
		if err == nil {
			s.v.Book = prevBook
		}
		s.v.ExportChecks = nil
		s.loadPublication()
		s.v.Orphans = s.scanOrphans()
		return err
	}); e != nil {
		return e
	}
	return nil
}

func (s *studio) trashFolder(ctx context.Context, dir string) (string, error) {
	return trashStagedFolder(ctx, s.base, dir)
}

func stageRetirement(src, trash string, files []string, move func(string) (string, error), commit func() error) error {
	return stageRetirementChecked(src, trash, files, nil, move, commit)
}

func stageRetirementChecked(src, trash string, files []string, verify func(string) error, move func(string) (string, error), commit func() error) error {
	return stageRetirementFlow(src, trash, files, verify, move, true, commit, nil)
}

func stageRetirementFlow(src, trash string, files []string, verify func(string) error, move func(string) (string, error), reversibleMove bool, commit func() error, rollbackCommit func() error) error {
	if len(files) == 0 {
		return commit()
	}
	dst, e := os.MkdirTemp(trash, "Runcask-")
	if e != nil {
		return e
	}
	moved := 0
	for _, n := range files {
		if n == "." || n == ".." || filepath.Base(n) != n {
			e = os.ErrInvalid
			break
		}
		if e = os.Rename(filepath.Join(src, n), filepath.Join(dst, n)); e != nil {
			break
		}
		moved++
	}
	restoreFiles := func(stageDir string) error {
		var rerr error
		for j := moved - 1; j >= 0; j-- {
			n := files[j]
			path := filepath.Join(src, n)
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				rerr = errors.Join(rerr, fmt.Errorf("原位置已有文件，请检查%s", trashLabel))
				continue
			}
			rerr = errors.Join(rerr, os.Rename(filepath.Join(stageDir, n), path))
		}
		_ = os.Remove(stageDir)
		return rerr
	}
	if e == nil && verify != nil {
		e = verify(dst)
	}
	if e != nil {
		return errors.Join(e, restoreFiles(dst))
	}
	if reversibleMove {
		var movedTo string
		movedTo, e = move(dst)
		if e == nil {
			dst = movedTo
			e = commit()
		}
		if e == nil {
			return nil
		}
		return errors.Join(e, restoreFiles(dst))
	}
	// Non-reversible OS trash (e.g. Windows Recycle Bin): commit catalog changes FIRST
	// while the staged folder is still locally restorable on the same volume.
	if e = commit(); e != nil {
		return errors.Join(e, restoreFiles(dst))
	}
	if _, e = move(dst); e != nil {
		if _, statErr := os.Stat(dst); statErr == nil {
			rerr := restoreFiles(dst)
			if rollbackCommit != nil {
				rerr = errors.Join(rerr, rollbackCommit())
			}
			return errors.Join(e, rerr)
		}
		return e
	}
	return nil
}
