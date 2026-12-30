package release

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runcask/internal/disk"
	"runcask/internal/probe"
	"runcask/internal/stream"
	"strings"
	"time"
)

const (
	migrationReceipt    = ".migrated-to-runcask"
	migrationProvenance = ".migrated-from-project2app"
)

type migrationMeta struct {
	LegacyRoot    string `json:"legacyRoot"`
	ProductID     string `json:"productId"`
	CurrentDigest string `json:"currentDigest,omitempty"`
	BackupsDigest string `json:"backupsDigest,omitempty"`
	MigratedAt    string `json:"migratedAt"`
}

type RootPlan struct {
	NewInstalled    bool
	NewHasData      bool
	LegacyInstalled bool
	LegacyHasData   bool
	NeedsMigration  bool
	ResumeArchive   bool
	InstalledRoot   string
	Previous        Product
}

type rootState struct {
	exists        bool
	hasProgram    bool
	hasCurrent    bool
	hasPrevious   bool
	hasBackups    bool
	migrated      bool
	hasProvenance bool
	hasOther      bool
}

func inspectRootState(dir string) (rootState, error) {
	var s rootState
	if dir == "" {
		return s, nil
	}
	st, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if !st.IsDir() {
		return s, fmt.Errorf("应用目录类型异常，请检查 %s", dir)
	}
	s.exists = true
	entries, err := os.ReadDir(dir)
	if err != nil {
		return s, err
	}
	for _, entry := range entries {
		name := entry.Name()
		switch {
		case name == migrationReceipt:
			s.migrated = true
		case name == "program":
			s.hasProgram = true
		case name == "current":
			s.hasCurrent = true
		case strings.HasPrefix(name, "previous-"):
			s.hasPrevious = true
		case name == "backups":
			if len(probe.Backups(dir)) > 0 {
				s.hasBackups = true
			}
		case name == migrationProvenance:
			s.hasProvenance = true
		case name == "instance.lock" || strings.HasPrefix(name, "migrated-current-") || strings.HasPrefix(name, "migrated-program-") || strings.HasPrefix(name, "migrated-previous-"):
			// Benign runtime lock or archived post-migration copy.
		case name == "studio":
			sub, err := os.ReadDir(filepath.Join(dir, "studio"))
			if err == nil {
				for _, item := range sub {
					if item.Name() != "instance.lock" {
						s.hasOther = true
						break
					}
				}
			}
		default:
			s.hasOther = true
		}
	}
	return s, nil
}

func (s rootState) hasData() bool {
	return s.hasCurrent || s.hasPrevious || s.hasBackups
}

func (s rootState) completedArchive() bool {
	return s.migrated && !s.hasProgram && !s.hasCurrent && !s.hasPrevious
}

func availableRecoveryHints(legacyRoot, newRoot string) string {
	var hints []string
	if legacyRoot != "" {
		if archived, _ := filepath.Glob(filepath.Join(legacyRoot, "migrated-current-*")); len(archived) > 0 {
			hints = append(hints, "旧目录归档数据："+strings.Join(archived, "、"))
		}
		if st, err := os.Lstat(filepath.Join(legacyRoot, "current")); err == nil && st.IsDir() {
			hints = append(hints, "旧目录原数据："+filepath.Join(legacyRoot, "current"))
		}
		if len(probe.Backups(legacyRoot)) > 0 {
			hints = append(hints, "旧目录备份："+filepath.Join(legacyRoot, "backups"))
		}
	}
	if newRoot != "" && len(probe.Backups(newRoot)) > 0 {
		hints = append(hints, "新目录备份："+filepath.Join(newRoot, "backups"))
	}
	if len(hints) == 0 {
		return "请先人工核查新旧应用目录后再重试。"
	}
	return "可用恢复来源：" + strings.Join(hints, "；") + "。请先核查或从备份恢复后再重试。"
}

func verifyResumableMigration(newRoot, legacyRoot, productID string) (bool, error) {
	if newRoot == "" {
		return false, nil
	}
	provPath := filepath.Join(newRoot, migrationProvenance)
	raw, err := os.ReadFile(provPath)
	if os.IsNotExist(err) {
		return false, nil
	}
	hints := availableRecoveryHints(legacyRoot, newRoot)
	if err != nil {
		return false, fmt.Errorf("上次迁移未完成且无法读取迁移记录（%s），已停止自动恢复。%s", provPath, hints)
	}
	var meta migrationMeta
	if json.Unmarshal(raw, &meta) != nil || meta.ProductID != productID {
		return false, fmt.Errorf("上次迁移未完成且迁移记录异常或项目标识不匹配，已停止自动恢复。%s", hints)
	}
	if legacyRoot == "" || filepath.Clean(meta.LegacyRoot) != filepath.Clean(legacyRoot) {
		return false, fmt.Errorf("上次迁移未完成且旧目录路径与迁移记录不一致（%s），已停止自动恢复。%s", meta.LegacyRoot, hints)
	}
	// Verify newRoot/program is intact and matches productID.
	newProg := filepath.Join(newRoot, "program")
	prod, err := InstalledProduct(newProg)
	if err != nil || prod.ID != productID {
		return false, fmt.Errorf("上次迁移未完成且新目录程序不完整，已停止自动恢复。%s", hints)
	}
	expectedSum, err := os.ReadFile(filepath.Join(newProg, receipt))
	if err != nil {
		return false, fmt.Errorf("上次迁移未完成且新目录程序校验记录缺失，已停止自动恢复。%s", hints)
	}
	if actualSum, err := programDigest(newProg); err != nil || actualSum != string(expectedSum) {
		return false, fmt.Errorf("上次迁移未完成且新目录程序已发生变化，已停止自动恢复。%s", hints)
	}

	// Independently verify newRoot/current whenever CurrentDigest is recorded,
	// even if legacyRoot/current has already been renamed to migrated-current-*.
	newCurPath := filepath.Join(newRoot, "current")
	legCurPath := filepath.Join(legacyRoot, "current")
	if meta.CurrentDigest != "" {
		st, err := os.Lstat(newCurPath)
		if err != nil || !st.IsDir() {
			return false, fmt.Errorf("上次迁移未完成且新目录数据目录缺失（%s），已停止自动恢复。%s", newCurPath, hints)
		}
		newSum, err := hashMigrationTree(newCurPath, nil)
		if err != nil || newSum != meta.CurrentDigest {
			return false, fmt.Errorf("上次迁移未完成且新目录数据内容与迁移记录不一致（%s），已停止自动恢复。%s", newCurPath, hints)
		}
		if lst, lerr := os.Lstat(legCurPath); lerr == nil {
			if !lst.IsDir() {
				return false, fmt.Errorf("上次迁移未完成且旧目录数据路径异常（%s），已停止自动恢复。%s", legCurPath, hints)
			}
			legSum, err := hashMigrationTree(legCurPath, nil)
			if err != nil || legSum != meta.CurrentDigest {
				return false, fmt.Errorf("上次迁移未完成且旧目录数据内容已发生变化（%s），已停止自动恢复。%s", legCurPath, hints)
			}
		} else if !os.IsNotExist(lerr) {
			return false, fmt.Errorf("上次迁移未完成且无法检查旧目录数据（%s），已停止自动恢复。%s", legCurPath, hints)
		}
	} else {
		if _, err := os.Lstat(newCurPath); !os.IsNotExist(err) {
			return false, fmt.Errorf("上次迁移未完成但新目录出现了未登记的数据目录（%s），已停止自动恢复。%s", newCurPath, hints)
		}
		if _, err := os.Lstat(legCurPath); !os.IsNotExist(err) {
			return false, fmt.Errorf("上次迁移未完成但旧目录出现了未登记的数据目录（%s），已停止自动恢复。%s", legCurPath, hints)
		}
	}

	// Independently verify backups in both newRoot and legacyRoot whenever BackupsDigest is recorded.
	newBakPath := filepath.Join(newRoot, "backups")
	legBakPath := filepath.Join(legacyRoot, "backups")
	if meta.BackupsDigest != "" {
		st, err := os.Lstat(newBakPath)
		if err != nil || !st.IsDir() {
			return false, fmt.Errorf("上次迁移未完成且新目录备份目录缺失（%s），已停止自动恢复。%s", newBakPath, hints)
		}
		newSum, err := hashMigrationTree(newBakPath, nil)
		if err != nil || newSum != meta.BackupsDigest {
			return false, fmt.Errorf("上次迁移未完成且新目录备份与迁移记录不一致（%s），已停止自动恢复。%s", newBakPath, hints)
		}
		lst, lerr := os.Lstat(legBakPath)
		if lerr != nil || !lst.IsDir() {
			return false, fmt.Errorf("上次迁移未完成且旧目录备份缺失（%s），已停止自动恢复。%s", legBakPath, hints)
		}
		legSum, err := hashMigrationTree(legBakPath, nil)
		if err != nil || legSum != meta.BackupsDigest {
			return false, fmt.Errorf("上次迁移未完成且旧目录备份与迁移记录不一致（%s），已停止自动恢复。%s", legBakPath, hints)
		}
	} else if len(probe.Backups(newRoot)) > 0 || len(probe.Backups(legacyRoot)) > 0 {
		return false, fmt.Errorf("上次迁移未完成且出现了未登记的备份文件，已停止自动恢复。%s", hints)
	}
	return true, nil
}

// InspectRoots examines both the current Runcask root and legacy Project2App root
// for product p. When both directories contain live installations or data, it
// returns an explicit error instead of risking silent overwrite or split-brain data.
func InspectRoots(newRoot, legacyRoot string, p Product) (RootPlan, error) {
	if err := p.Validate(); err != nil {
		return RootPlan{}, err
	}
	if legacyRoot != "" && filepath.Clean(legacyRoot) == filepath.Clean(newRoot) {
		legacyRoot = ""
	}
	newState, err := inspectRootState(newRoot)
	if err != nil {
		return RootPlan{}, err
	}
	legacyState, err := inspectRootState(legacyRoot)
	if err != nil {
		return RootPlan{}, err
	}

	var newProd Product
	if newState.hasProgram {
		newProd, err = InstalledProduct(filepath.Join(newRoot, "program"))
		if err != nil {
			return RootPlan{}, err
		}
		if newProd.ID != p.ID {
			return RootPlan{}, errors.New("已有程序的项目标识与安装包不一致，已停止")
		}
	}

	legacyCompleted := legacyState.completedArchive()
	var legacyProd Product
	if !legacyCompleted && legacyState.hasProgram {
		legacyProd, err = InstalledProduct(filepath.Join(legacyRoot, "program"))
		if err != nil {
			return RootPlan{}, err
		}
		if legacyProd.ID != p.ID {
			return RootPlan{}, errors.New("旧版安装目录的项目标识与安装包不一致，已停止")
		}
	}

	// If an interrupted migration provenance marker is present in newRoot, ALWAYS verify
	// newRoot data integrity against the recorded digests before allowing resume or upgrade,
	// even when legacyRoot/current was already archived or legacyRoot/program already removed.
	if newState.hasProvenance {
		resumable, vErr := verifyResumableMigration(newRoot, legacyRoot, p.ID)
		if vErr != nil {
			return RootPlan{}, vErr
		}
		if resumable {
			return RootPlan{
				NewInstalled:  true,
				NewHasData:    newState.hasData(),
				ResumeArchive: true,
				InstalledRoot: newRoot,
				Previous:      newProd,
			}, nil
		}
	}

	newActive := newState.hasProgram || newState.hasData() || newState.hasOther
	legacyActive := !legacyCompleted && (legacyState.hasProgram || legacyState.hasData())

	if newActive && legacyActive {
		return RootPlan{}, fmt.Errorf("检测到新旧两个应用目录同时存在数据或程序（%s 与 %s），为防止覆盖已有业务数据，已停止自动迁移。请先备份并手工整理后再重试", legacyRoot, newRoot)
	}

	plan := RootPlan{
		NewInstalled:    newState.hasProgram,
		NewHasData:      newState.hasData(),
		LegacyInstalled: !legacyCompleted && legacyState.hasProgram,
		LegacyHasData:   !legacyCompleted && legacyState.hasData(),
		Previous:        p,
	}
	if legacyActive {
		plan.NeedsMigration = true
		if plan.LegacyInstalled {
			plan.InstalledRoot = legacyRoot
			plan.Previous = legacyProd
		}
		return plan, nil
	}
	if plan.NewInstalled {
		plan.InstalledRoot = newRoot
		plan.Previous = newProd
	}
	return plan, nil
}

func treeSize(dir string, skip func(rel string, d fs.DirEntry) bool) (int64, error) {
	var total int64
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if rel != "." && skip != nil && skip(rel, d) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("迁移目录包含链接或非常规文件 %s", rel)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		return nil
	})
	return total, err
}

func hashMigrationTree(dir string, skip func(rel string, d fs.DirEntry) bool) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if rel != "." && skip != nil && skip(rel, d) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			fmt.Fprintf(h, "d %q\n", filepath.ToSlash(rel))
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("迁移目录包含链接或非常规文件 %s", rel)
		}
		sum, err := hash(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "f %q %s\n", filepath.ToSlash(rel), sum)
		return nil
	})
	return fmt.Sprintf("%x", h.Sum(nil)), err
}

func copyVerifiedTree(src, dst string, skip func(rel string, d fs.DirEntry) bool) error {
	before, err := hashMigrationTree(src, skip)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0700); err != nil {
		return err
	}
	err = filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if !filepath.IsLocal(rel) {
			return errors.New("迁移路径异常")
		}
		if skip != nil && skip(rel, d) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.Mkdir(target, 0700)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("拒绝迁移链接或非常规文件 %s", rel)
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = stream.Copy(context.Background(), out, in)
		return errors.Join(err, out.Close())
	})
	if err != nil {
		return err
	}
	after, err := hashMigrationTree(dst, nil)
	if err != nil {
		return err
	}
	if after != before {
		return errors.New("迁移副本校验不一致，已保留原目录数据")
	}
	recheck, err := hashMigrationTree(src, skip)
	if err != nil || recheck != before {
		return errors.New("迁移期间原目录数据发生变化，已取消切换")
	}
	return nil
}

// InstallWithMigration installs src into newRoot, safely backing up and migrating
// an existing Project2App installation/data tree from legacyRoot when present.
func InstallWithMigration(src, newRoot, legacyRoot string) error {
	pkg, err := PackageProduct(src)
	if err != nil {
		return err
	}
	plan, err := InspectRoots(newRoot, legacyRoot, pkg)
	if err != nil {
		return err
	}
	if plan.ResumeArchive {
		if err := resumeInterruptedMigration(newRoot, legacyRoot, pkg); err != nil {
			return err
		}
		return Install(src, newRoot)
	}
	if !plan.NeedsMigration {
		return Install(src, newRoot)
	}

	legacyStudioUnlock, err := probe.Lock(filepath.Join(legacyRoot, "studio"))
	if err != nil {
		return errors.New("请先退出旧版工作台")
	}
	defer legacyStudioUnlock()
	legacyUnlock, err := probe.Lock(legacyRoot)
	if err != nil {
		return err
	}
	defer legacyUnlock()

	// Re-check under lock so concurrent modifications cannot trigger a conflicting write.
	plan, err = InspectRoots(newRoot, legacyRoot, pkg)
	if err != nil {
		return err
	}
	if plan.ResumeArchive {
		legacyUnlock()
		legacyStudioUnlock()
		if err := resumeInterruptedMigration(newRoot, legacyRoot, pkg); err != nil {
			return err
		}
		return Install(src, newRoot)
	}
	if !plan.NeedsMigration {
		return Install(src, newRoot)
	}
	if _, blocked := probe.Interrupted(legacyRoot); blocked {
		return errors.New("旧版数据目录存在未完成的数据切换，请先恢复原数据后再升级")
	}

	parent := filepath.Dir(newRoot)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}

	// 1. Fully unpack and verify the new installer before touching legacy data.
	tmpProg, err := os.MkdirTemp(parent, ".install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpProg)
	if err := Expand(src, tmpProg); err != nil {
		return fmt.Errorf("解包校验失败 %w", err)
	}
	if err := recordProgram(tmpProg); err != nil {
		return err
	}

	// 2. Verify DB schema compatibility and create a verified cold backup in legacyRoot BEFORE migration.
	if err := probe.BeforeUpgrade(legacyRoot, filepath.Join(tmpProg, "app")); err != nil {
		return err
	}

	// 3. Measure space required for the verified copy of legacy data and backups.
	var copyBytes int64
	skipUpdates := func(rel string, d fs.DirEntry) bool {
		base := filepath.Base(rel)
		return base == "instance.lock" || base == "pending.json" || (strings.HasPrefix(base, "agent-") && strings.HasSuffix(base, ".exe"))
	}
	for _, item := range []struct {
		rel  string
		skip func(string, fs.DirEntry) bool
	}{
		{"current", nil},
		{"backups", nil},
		{filepath.Join("studio", "updates"), skipUpdates},
	} {
		p := filepath.Join(legacyRoot, item.rel)
		if st, err := os.Lstat(p); err == nil && st.IsDir() {
			n, err := treeSize(p, item.skip)
			if err != nil {
				return err
			}
			copyBytes += n
		}
	}
	if copyBytes > 0 {
		if err := disk.Check(parent, "迁移旧版数据", copyBytes); err != nil {
			return err
		}
	}

	// 4. Assemble and verify the complete new root in a staging directory.
	stageRoot, err := os.MkdirTemp(parent, ".migrate-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stageRoot)

	var currentDigest, backupsDigest string
	for _, item := range []struct {
		rel  string
		skip func(string, fs.DirEntry) bool
		dst  *string
	}{
		{"current", nil, &currentDigest},
		{"backups", nil, &backupsDigest},
		{filepath.Join("studio", "updates"), skipUpdates, nil},
	} {
		srcDir := filepath.Join(legacyRoot, item.rel)
		if st, err := os.Lstat(srcDir); err == nil && st.IsDir() {
			if err := copyVerifiedTree(srcDir, filepath.Join(stageRoot, item.rel), item.skip); err != nil {
				return err
			}
			if item.dst != nil {
				sum, err := hashMigrationTree(filepath.Join(stageRoot, item.rel), nil)
				if err != nil {
					return err
				}
				*item.dst = sum
			}
		} else if err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if err := moveProgram(tmpProg, filepath.Join(stageRoot, "program")); err != nil {
		return err
	}
	provBytes, err := json.Marshal(migrationMeta{
		LegacyRoot:    filepath.Clean(legacyRoot),
		ProductID:     pkg.ID,
		CurrentDigest: currentDigest,
		BackupsDigest: backupsDigest,
		MigratedAt:    time.Now().Format(time.RFC3339),
	})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stageRoot, migrationProvenance), append(provBytes, '\n'), 0600); err != nil {
		return err
	}

	// Verify legacyRoot is writable before committing newRoot so archival can complete cleanly.
	probeFile, err := os.CreateTemp(legacyRoot, ".migrate-check-")
	if err != nil {
		return fmt.Errorf("旧版目录不可写，无法完成迁移归档：%w", err)
	}
	probeName := probeFile.Name()
	_ = probeFile.Close()
	_ = os.Remove(probeName)

	// 5. Commit stageRoot -> newRoot atomically (cleaning up benign empty/lock-only newRoot first).
	if err := removeBenignEmptyRoot(newRoot); err != nil {
		return err
	}
	if err := disk.Rename(stageRoot, newRoot); err != nil {
		return err
	}

	// 6. Archive legacy live state and program with full error checking to prevent split-brain or stuck upgrades.
	if err := finalizeLegacyRoot(legacyRoot, newRoot, pkg); err != nil {
		return fmt.Errorf("新目录已准备就绪（%s），但旧目录归档未完成，请关闭占用旧目录的程序后重试：%w", newRoot, err)
	}
	if err := os.Remove(filepath.Join(newRoot, migrationProvenance)); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("清理迁移过程标记失败，请检查目录权限后重试：%w", err)
	}
	return nil
}

func resumeInterruptedMigration(newRoot, legacyRoot string, pkg Product) error {
	legacyStudioUnlock, err := probe.Lock(filepath.Join(legacyRoot, "studio"))
	if err != nil {
		return errors.New("请先退出旧版工作台")
	}
	defer legacyStudioUnlock()
	legacyUnlock, err := probe.Lock(legacyRoot)
	if err != nil {
		return err
	}
	defer legacyUnlock()
	newStudioUnlock, err := probe.Lock(filepath.Join(newRoot, "studio"))
	if err != nil {
		return errors.New("请先退出工作台")
	}
	defer newStudioUnlock()
	newUnlock, err := probe.Lock(newRoot)
	if err != nil {
		return err
	}
	defer newUnlock()
	resumable, vErr := verifyResumableMigration(newRoot, legacyRoot, pkg.ID)
	if vErr != nil {
		return vErr
	}
	if !resumable {
		return fmt.Errorf("检测到新旧两个应用目录同时存在数据或程序（%s 与 %s），且数据已不再一致，已停止自动恢复", legacyRoot, newRoot)
	}
	legacyState, err := inspectRootState(legacyRoot)
	if err != nil {
		return err
	}
	if !legacyState.completedArchive() {
		if err := finalizeLegacyRoot(legacyRoot, newRoot, pkg); err != nil {
			return fmt.Errorf("继续完成旧目录归档失败：%w", err)
		}
	}
	if err := os.Remove(filepath.Join(newRoot, migrationProvenance)); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("清理迁移过程标记失败，请检查目录权限后重试：%w", err)
	}
	return nil
}

// removeBenignEmptyRoot removes dir only if it contains no live data, program, or user files
// (at most leftover instance.lock / studio/instance.lock files from an earlier empty check).
func removeBenignEmptyRoot(dir string) error {
	st, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errors.New("目标目录被占用，已中止迁移")
	}
	rs, err := inspectRootState(dir)
	if err != nil {
		return err
	}
	if rs.hasProgram || rs.hasData() || rs.hasOther || rs.migrated {
		return errors.New("目标目录非空，已中止迁移以保护已有文件")
	}
	studioDir := filepath.Join(dir, "studio")
	if sst, err := os.Lstat(studioDir); err == nil {
		if !sst.IsDir() {
			return errors.New("目标目录非空，已中止迁移以保护已有文件")
		}
		lockPath := filepath.Join(studioDir, "instance.lock")
		if lst, err := os.Lstat(lockPath); err == nil {
			if !lst.Mode().IsRegular() {
				return errors.New("目标目录非空，已中止迁移以保护已有文件")
			}
			if err := os.Remove(lockPath); err != nil {
				return fmt.Errorf("无法清理目标目录残留锁文件，请确认无其他工作台运行：%w", err)
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := os.Remove(studioDir); err != nil {
			return errors.New("目标目录非空，已中止迁移以保护已有文件")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	rootLock := filepath.Join(dir, "instance.lock")
	if lst, err := os.Lstat(rootLock); err == nil {
		if !lst.Mode().IsRegular() {
			return errors.New("目标目录非空，已中止迁移以保护已有文件")
		}
		if err := os.Remove(rootLock); err != nil {
			return fmt.Errorf("无法清理目标目录残留锁文件，请确认无其他实例运行：%w", err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.Remove(dir); err != nil {
		return errors.New("目标目录非空，已中止迁移以保护已有文件")
	}
	return nil
}

func writeReceiptAtomic(dir string, payload []byte) error {
	tmp, err := os.CreateTemp(dir, ".migrated-receipt-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(payload)
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return disk.Rename(tmp.Name(), filepath.Join(dir, migrationReceipt))
}

func finalizeLegacyRoot(legacyRoot, newRoot string, pkg Product) error {
	stamp := time.Now().Format("20060102-150405.000000000")
	if _, err := os.Lstat(filepath.Join(legacyRoot, "current")); err == nil {
		if err := disk.Rename(filepath.Join(legacyRoot, "current"), filepath.Join(legacyRoot, "migrated-current-"+stamp)); err != nil {
			return fmt.Errorf("归档旧版数据目录失败：%w", err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	entries, err := os.ReadDir(legacyRoot)
	if err != nil {
		return fmt.Errorf("读取旧版目录失败：%w", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "previous-") {
			continue
		}
		if err := disk.Rename(filepath.Join(legacyRoot, name), filepath.Join(legacyRoot, "migrated-"+name+"-"+stamp)); err != nil {
			return fmt.Errorf("归档旧版残留切换目录 %s 失败：%w", name, err)
		}
	}
	legacyProgram := filepath.Join(legacyRoot, "program")
	if _, err := os.Lstat(legacyProgram); err == nil {
		removed := false
		if expectedSum, err := os.ReadFile(filepath.Join(legacyProgram, receipt)); err == nil {
			if actual, err := programDigest(legacyProgram); err == nil && actual == string(expectedSum) {
				if err := os.RemoveAll(legacyProgram); err != nil {
					return fmt.Errorf("移除旧版程序目录失败：%w", err)
				}
				removed = true
			}
		}
		if !removed {
			if err := disk.Rename(legacyProgram, filepath.Join(legacyRoot, "migrated-program-"+stamp)); err != nil {
				return fmt.Errorf("归档旧版程序目录失败：%w", err)
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	note, err := json.Marshal(struct {
		Target     string `json:"target"`
		ProductID  string `json:"productId"`
		Version    string `json:"version"`
		MigratedAt string `json:"migratedAt"`
	}{
		Target:     newRoot,
		ProductID:  pkg.ID,
		Version:    pkg.Version,
		MigratedAt: time.Now().Format(time.RFC3339),
	})
	if err != nil {
		return err
	}
	if err := writeReceiptAtomic(legacyRoot, append(note, '\n')); err != nil {
		return fmt.Errorf("写入旧版迁移标记失败：%w", err)
	}
	return nil
}
