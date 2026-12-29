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
	"strings"
)

var managed = []string{"bin/studio", "bin/pack", "bin/runcask", "bin/studio.exe", "bin/setup-stub.exe", "tools/portable.sh", "tools/java-runtimes.sh", "tools/windows-deps.sh", "Windows-C2C/deps/jre.zip", "Windows-C2C/deps/mysql.zip", "Windows-C2C/deps/dotnet.zip", "Windows-C2C/deps/win-x64-based-readytorun.zip", "PORTABLE.md", "Runcask.app", "distribution.version", "distribution.json"}

// optionalInPrior lists managed files introduced after 1.5.4 that may be absent
// from an older Mac distribution being upgraded in place.
var optionalInPrior = map[string]bool{
	"tools/windows-deps.sh": true,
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
	b, e := os.ReadFile(filepath.Join(root, "distribution.json"))
	var hashes map[string]string
	if e != nil || json.Unmarshal(b, &hashes) != nil {
		return errors.New("工作台文件清单无效")
	}
	for _, item := range managed {
		if item == "distribution.json" {
			continue
		}
		rel := filepath.FromSlash(item)
		path := filepath.Join(root, rel)
		if optionalInPrior[item] {
			if _, ok := hashes[item]; !ok {
				if _, err := os.Lstat(path); os.IsNotExist(err) {
					continue
				}
			}
		}
		real, e := filepath.EvalSymlinks(path)
		if e != nil || real != path {
			return errors.New("工作台目录缺失或含链接")
		}
		e = filepath.WalkDir(path, func(file string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			if !d.Type().IsRegular() {
				return errors.New("工作台中含异常文件")
			}
			name, _ := filepath.Rel(root, file)
			sum, e := release.HashContext(ctx, file)
			if e != nil || hashes[filepath.ToSlash(name)] != sum {
				return fmt.Errorf("工作台文件已改变，保留原文件 %s", name)
			}
			delete(hashes, filepath.ToSlash(name))
			return nil
		})
		if e != nil {
			return e
		}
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

// Swap only the managed program files. Preserve projects, examples, exports and previous binaries.
func swapMac(base, fresh, backup string, names []string, validate func() error) (err error) {
	type swapped struct {
		name     string
		hadPrior bool
	}
	var moved []swapped
	defer func() {
		if err == nil {
			return
		}
		for j := len(moved) - 1; j >= 0; j-- {
			item := moved[j]
			live := filepath.Join(base, item.name)
			if e := os.Rename(live, filepath.Join(fresh, item.name)); e != nil {
				err = errors.Join(err, e)
				continue
			}
			if item.hadPrior {
				err = errors.Join(err, os.Rename(filepath.Join(backup, item.name), live))
			}
		}
	}()
	for _, n := range names {
		live, old := filepath.Join(base, n), filepath.Join(backup, n)
		freshPath := filepath.Join(fresh, n)
		hadPrior := true
		if _, err := os.Lstat(live); os.IsNotExist(err) && optionalInPrior[n] {
			hadPrior = false
		}
		if hadPrior {
			if e := os.MkdirAll(filepath.Dir(old), 0700); e != nil {
				return e
			}
			if e := os.Rename(live, old); e != nil {
				return e
			}
		} else if e := os.MkdirAll(filepath.Dir(live), 0700); e != nil {
			return e
		}
		if e := os.Rename(freshPath, live); e != nil {
			if hadPrior {
				return errors.Join(e, os.Rename(old, live))
			}
			return e
		}
		moved = append(moved, swapped{name: n, hadPrior: hadPrior})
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
	if e = confirmOffer(ctx, s, d, MacID, current); e != nil {
		return e
	}
	old, e := os.MkdirTemp(base, ".previous-"+current+"-")
	if e != nil {
		return e
	}
	if err := swapMac(base, fresh, old, managed, func() error { return checkMac(ctx, base, d.Entry.Version) }); err != nil {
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
	// Extra files outside the receipt must never be removed.
	if err = filepath.WalkDir(dir, func(f string, d fs.DirEntry, e error) error {
		if e != nil || f == dir {
			return e
		}
		rel, _ := filepath.Rel(dir, f)
		for _, key := range managed {
			if rel == key || strings.HasPrefix(rel, key+"/") || d.IsDir() && strings.HasPrefix(key, rel+"/") {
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
