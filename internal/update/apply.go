package update

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runcask/internal/disk"
	"runcask/internal/release"
	"slices"
	"strings"
)

var requiredMacFiles = []string{
	"bin/studio",
	"bin/pack",
	"bin/runcask",
	"bin/studio.exe",
	"bin/setup-stub.exe",
	"tools/portable.sh",
	"tools/java-runtimes.sh",
	"PORTABLE.md",
	"distribution.version",
	"Runcask.app/Contents/Info.plist",
	"Runcask.app/Contents/MacOS/Runcask",
}

// The offline installers ship all four archives. Lite fetches them separately,
// so local downloads have no entries in its signed update package's receipt.
var offlineMacFiles = []string{
	"Windows-C2C/deps/jre.zip",
	"Windows-C2C/deps/mysql.zip",
	"Windows-C2C/deps/dotnet.zip",
	"Windows-C2C/deps/win-x64-based-readytorun.zip",
}

func allowedMacPath(name string) bool {
	if !fs.ValidPath(name) || name == "." || name == "distribution.json" || strings.Contains(name, "\\") {
		return false
	}
	if name == "PORTABLE.md" || name == "distribution.version" {
		return true
	}
	for _, prefix := range []string{"Runcask.app/", "bin/", "tools/", "Windows-C2C/deps/"} {
		if strings.HasPrefix(name, prefix) {
			rest := strings.TrimPrefix(name, prefix)
			return rest != "" && !strings.HasPrefix(rest, ".")
		}
	}
	return false
}

func readMacReceipt(root string) (map[string]string, error) {
	b, e := os.ReadFile(filepath.Join(root, "distribution.json"))
	var hashes map[string]string
	if e != nil || json.Unmarshal(b, &hashes) != nil || len(hashes) == 0 {
		return nil, errors.New("工作台文件清单无效")
	}
	for name := range hashes {
		if !allowedMacPath(name) {
			return nil, fmt.Errorf("工作台清单包含未受管路径 %s", name)
		}
	}
	for _, req := range requiredMacFiles {
		if hashes[req] == "" {
			return nil, fmt.Errorf("工作台清单缺少核心文件 %s", req)
		}
	}
	offline := false
	for _, name := range offlineMacFiles {
		if _, ok := hashes[name]; ok {
			offline = true
			break
		}
	}
	if offline {
		for _, name := range offlineMacFiles {
			if hashes[name] == "" {
				return nil, fmt.Errorf("离线工作台清单缺少组件 %s", name)
			}
		}
	} else if hashes["tools/windows-deps.sh"] == "" {
		return nil, errors.New("精简工作台清单缺少组件下载脚本")
	}
	return hashes, nil
}

func IsDistribution(root string) bool {
	for _, n := range []string{"distribution.json", "distribution.version"} {
		st, e := os.Lstat(filepath.Join(root, n))
		if e != nil || !st.Mode().IsRegular() {
			return false
		}
	}
	return true
}

func checkMac(ctx context.Context, root, version string) error {
	if !IsDistribution(root) {
		return errors.New("仅完整解压的 Mac 分发目录可自动安装更新")
	}
	data, e := os.ReadFile(filepath.Join(root, "distribution.version"))
	if e != nil || strings.TrimSpace(string(data)) != version {
		return errors.New("Mac 版本不匹配")
	}
	hashes, e := readMacReceipt(root)
	if e != nil {
		return e
	}
	// Walk Runcask.app completely so unmanifested files inside the bundle are rejected.
	appPath := filepath.Join(root, "Runcask.app")
	realApp, e := filepath.EvalSymlinks(appPath)
	if e != nil || realApp != appPath {
		return errors.New("工作台目录缺失或含链接")
	}
	e = filepath.WalkDir(appPath, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !d.Type().IsRegular() {
			return errors.New("工作台中含异常文件")
		}
		name, _ := filepath.Rel(root, file)
		slash := filepath.ToSlash(name)
		sum, e := release.HashContext(ctx, file)
		if e != nil || hashes[slash] != sum {
			return fmt.Errorf("工作台文件已改变，保留原文件 %s", name)
		}
		delete(hashes, slash)
		return nil
	})
	if e != nil {
		return e
	}
	// Verify every remaining manifested file outside Runcask.app in deterministic order.
	remaining := make([]string, 0, len(hashes))
	for name := range hashes {
		if strings.HasPrefix(name, "Runcask.app/") {
			return errors.New("工作台清单与文件不一致")
		}
		remaining = append(remaining, name)
	}
	slices.Sort(remaining)
	for _, name := range remaining {
		path := filepath.Join(root, filepath.FromSlash(name))
		real, e := filepath.EvalSymlinks(path)
		if e != nil || real != path {
			return errors.New("工作台目录缺失或含链接")
		}
		st, e := os.Lstat(path)
		if e != nil || !st.Mode().IsRegular() {
			return errors.New("工作台中含异常文件")
		}
		sum, e := release.HashContext(ctx, path)
		if e != nil || hashes[name] != sum {
			return fmt.Errorf("工作台文件已改变，保留原文件 %s", name)
		}
		delete(hashes, name)
	}
	if len(hashes) != 0 {
		return errors.New("工作台清单与文件不一致")
	}
	for _, n := range []string{"Runcask.app", "bin/studio", "bin/pack", "bin/runcask"} {
		if e := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", filepath.Join(root, n)).Run(); e != nil {
			return errors.New("Mac 签名完整性验证失败")
		}
	}
	return nil
}

type macSwapItem struct {
	name     string
	hadPrior bool
	hasFresh bool
}

func planMacSwap(oldHashes, newHashes map[string]string) []macSwapItem {
	seen := map[string]bool{}
	var files []string
	for name := range oldHashes {
		if !strings.HasPrefix(name, "Runcask.app/") && !seen[name] {
			seen[name] = true
			files = append(files, name)
		}
	}
	for name := range newHashes {
		if !strings.HasPrefix(name, "Runcask.app/") && !seen[name] {
			seen[name] = true
			files = append(files, name)
		}
	}
	slices.Sort(files)
	items := make([]macSwapItem, 0, len(files)+2)
	for _, name := range files {
		_, hadPrior := oldHashes[name]
		_, hasFresh := newHashes[name]
		items = append(items, macSwapItem{name: name, hadPrior: hadPrior, hasFresh: hasFresh})
	}
	items = append(items,
		macSwapItem{name: "Runcask.app", hadPrior: true, hasFresh: true},
		macSwapItem{name: "distribution.json", hadPrior: true, hasFresh: true},
	)
	return items
}

// Swap only the managed program files declared by the old and new receipts.
// Preserve projects, examples, exports and previous binaries.
func swapMac(base, fresh, backup string, items []macSwapItem, validate func() error) (err error) {
	var moved []macSwapItem
	defer func() {
		if err == nil {
			return
		}
		for j := len(moved) - 1; j >= 0; j-- {
			item := moved[j]
			rel := filepath.FromSlash(item.name)
			live := filepath.Join(base, rel)
			if item.hasFresh {
				if e := os.Rename(live, filepath.Join(fresh, rel)); e != nil {
					err = errors.Join(err, e)
					continue
				}
			}
			if item.hadPrior {
				err = errors.Join(err, os.Rename(filepath.Join(backup, rel), live))
			}
		}
	}()
	for _, item := range items {
		rel := filepath.FromSlash(item.name)
		live, old, freshPath := filepath.Join(base, rel), filepath.Join(backup, rel), filepath.Join(fresh, rel)
		if item.hadPrior {
			if e := os.MkdirAll(filepath.Dir(old), 0700); e != nil {
				return e
			}
			if e := os.Rename(live, old); e != nil {
				return e
			}
		} else {
			if _, e := os.Lstat(live); !os.IsNotExist(e) {
				if e == nil {
					return fmt.Errorf("工作台已存在未受管文件 %s，保留原版本", item.name)
				}
				return e
			}
			if e := os.MkdirAll(filepath.Dir(live), 0700); e != nil {
				return e
			}
		}
		if item.hasFresh {
			if e := os.Rename(freshPath, live); e != nil {
				if item.hadPrior {
					return errors.Join(e, os.Rename(old, live))
				}
				return e
			}
		}
		moved = append(moved, item)
	}
	return validate()
}
func ApplyMac(ctx context.Context, root, folder string, s Source, d Document, current string) error {
	if e := Recheck(ctx, s, d, MacID, current, folder); e != nil {
		return e
	}
	base, e := filepath.EvalSymlinks(root)
	if e != nil {
		return e
	}
	if e = checkMac(ctx, base, current); e != nil {
		return e
	}
	oldHashes, e := readMacReceipt(base)
	if e != nil {
		return e
	}
	pkg := Package(folder, d)
	z, e := zip.OpenReader(pkg)
	if e != nil {
		return e
	}
	defer z.Close()
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		if !fs.ValidPath(name) || !strings.HasPrefix(name+"/", "Runcask/") || !f.FileInfo().IsDir() && !f.Mode().IsRegular() {
			return errors.New("更新压缩包路径或文件类型无效")
		}
	}
	if e = disk.CheckArchive(base, "解开工作台更新", z.File, nil); e != nil {
		return e
	}
	tmp, e := os.MkdirTemp(base, ".update-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(tmp)
	if e = exec.CommandContext(ctx, "/usr/bin/ditto", "-x", "-k", pkg, tmp).Run(); e != nil {
		return errors.New("更新解压失败")
	}
	fresh := filepath.Join(tmp, "Runcask")
	if e = checkMac(ctx, fresh, d.Entry.Version); e != nil {
		return e
	}
	newHashes, e := readMacReceipt(fresh)
	if e != nil {
		return e
	}
	if e = confirmOffer(ctx, s, d, MacID, current); e != nil {
		return e
	}
	old, e := os.MkdirTemp(base, ".previous-"+current+"-")
	if e != nil {
		return e
	}
	items := planMacSwap(oldHashes, newHashes)
	if err := swapMac(base, fresh, old, items, func() error { return checkMac(ctx, base, d.Entry.Version) }); err != nil {
		return err
	}
	// Only the previous successful update may nominate a rollback directory.
	pointer := filepath.Join(folder, "rollback-name")
	last, _ := os.ReadFile(pointer)
	if err := os.WriteFile(pointer, []byte(filepath.Base(old)), 0600); err == nil && string(last) != filepath.Base(old) {
		pruneRollback(ctx, base, string(last))
	}
	return nil
}
func pruneRollback(ctx context.Context, base, name string) {
	if filepath.Base(name) != name || !strings.HasPrefix(name, ".previous-") {
		return
	}
	dir := filepath.Join(base, name)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return
	}
	b, err := os.ReadFile(filepath.Join(dir, "distribution.version"))
	if err != nil || checkMac(ctx, dir, strings.TrimSpace(string(b))) != nil {
		return
	}
	hashes, err := readMacReceipt(dir)
	if err != nil {
		return
	}
	allowedKeys := make([]string, 0, len(hashes)+1)
	for k := range hashes {
		allowedKeys = append(allowedKeys, k)
	}
	allowedKeys = append(allowedKeys, "distribution.json")
	// Extra files outside the receipt must never be removed.
	if err = filepath.WalkDir(dir, func(f string, d fs.DirEntry, e error) error {
		if e != nil || f == dir {
			return e
		}
		rel, _ := filepath.Rel(dir, f)
		rel = filepath.ToSlash(rel)
		for _, key := range allowedKeys {
			if rel == key || d.IsDir() && strings.HasPrefix(key, rel+"/") {
				return nil
			}
		}
		return errors.New("额外文件")
	}); err == nil {
		_ = os.RemoveAll(dir)
	}
}
func ApplyWindows(ctx context.Context, root, folder string, s Source, d Document) error {
	prior, e := release.InstalledProduct(filepath.Join(root, "program"))
	if e != nil {
		return e
	}
	if e = Recheck(ctx, s, d, prior.ID, prior.Version, folder); e != nil {
		return e
	}
	if e = confirmOffer(ctx, s, d, prior.ID, prior.Version); e != nil {
		return e
	}
	return release.InstallUpdate(Package(folder, d), root, prior)
}
