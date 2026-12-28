package release

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"project2app/internal/probe"
)

const receipt = ".program.sha256"

func programDigest(dir string) (string, error) {
	h := sha256.New()
	e := filepath.WalkDir(dir, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return errors.New("安装目录含链接或特殊文件")
		}
		rel, e := filepath.Rel(dir, p)
		if e != nil {
			return e
		}
		if rel == receipt {
			return nil
		}
		sum, e := hash(p)
		if e != nil {
			return e
		}
		fmt.Fprintf(h, "%q %s\n", rel, sum)
		return nil
	})
	return fmt.Sprintf("%x", h.Sum(nil)), e
}
func recordProgram(dir string) error {
	sum, e := programDigest(dir)
	if e != nil {
		return e
	}
	return os.WriteFile(filepath.Join(dir, receipt), []byte(sum), 0600)
}
func Uninstall(root string) error {
	studio, e := probe.Lock(filepath.Join(root, "studio"))
	if e != nil {
		return errors.New("请先退出工作台")
	}
	defer studio()
	unlock, e := probe.Lock(root)
	if e != nil {
		return e
	}
	defer unlock()
	dir := filepath.Join(root, "program")
	info, e := os.Lstat(dir)
	if e != nil || !info.IsDir() {
		return errors.New("未找到已安装程序")
	}
	expected, e := os.ReadFile(filepath.Join(dir, receipt))
	if e != nil {
		return e
	}
	actual, e := programDigest(dir)
	if e != nil || actual != string(expected) {
		return errors.New("程序目录出现额外文件或已更改，为避免误删已停止")
	}
	return os.RemoveAll(dir)
}
