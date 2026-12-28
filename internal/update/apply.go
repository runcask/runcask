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
	"project2app/internal/disk"
	"project2app/internal/release"
	"strings"
)

var managed = []string{"bin/studio", "bin/pack", "bin/project2app", "bin/studio.exe", "bin/setup-stub.exe", "tools/portable.sh", "tools/java-runtimes.sh", "Windows-C2C/deps/jre.zip", "Windows-C2C/deps/mysql.zip", "Windows-C2C/deps/dotnet.zip", "Windows-C2C/deps/win-x64-based-readytorun.zip", "PORTABLE.md", "Project2App.app", "distribution.version", "distribution.json"}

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
	for _, n := range []string{"Project2App.app", "bin/studio", "bin/pack", "bin/project2app"} {
		if e := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", filepath.Join(root, n)).Run(); e != nil {
			return errors.New("Mac 签名完整性验证失败")
		}
	}
	return nil
}

// Swap only the managed program files. Preserve projects, examples, exports and previous binaries.
func swapMac(base, fresh, backup string, names []string, validate func() error) (err error) {
	var moved []string
	defer func() {
		if err == nil {
			return
		}
		for j := len(moved) - 1; j >= 0; j-- {
			name := moved[j]
			live := filepath.Join(base, name)
			if e := os.Rename(live, filepath.Join(fresh, name)); e != nil {
				err = errors.Join(err, e)
				continue
			}
			err = errors.Join(err, os.Rename(filepath.Join(backup, name), live))
		}
	}()
	for _, n := range names {
		live, old := filepath.Join(base, n), filepath.Join(backup, n)
		if e := os.MkdirAll(filepath.Dir(old), 0700); e != nil {
			return e
		}
		if e := os.Rename(live, old); e != nil {
			return e
		}
		if e := os.Rename(filepath.Join(fresh, n), live); e != nil {
			return errors.Join(e, os.Rename(old, live))
		}
		moved = append(moved, n)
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
		if !fs.ValidPath(name) || !strings.HasPrefix(name+"/", "Project2App/") || !f.FileInfo().IsDir() && !f.Mode().IsRegular() {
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
	fresh := filepath.Join(tmp, "Project2App")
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
