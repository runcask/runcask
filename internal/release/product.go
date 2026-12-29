package release

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	PackageFormatLegacy  = 1
	PackageFormatCurrent = 2
	LauncherCurrent      = "Runcask.exe"
	LauncherLegacy       = "Project2App.exe"
)

type Branding struct{ Publisher, Welcome, Splash, Accent string }
type Product struct {
	ID, Title, Version string
	Brand              Branding
	Format             int `json:",omitempty"`
}

var accent = regexp.MustCompile(`^#[a-fA-F0-9]{6}$`)

func (b Branding) Validate() error {
	if b.Accent != "" && !accent.MatchString(b.Accent) {
		return errors.New("主题色需为六位十六进制色值")
	}
	for _, v := range []struct {
		s string
		n int
	}{{b.Publisher, 40}, {b.Welcome, 100}, {b.Splash, 50}} {
		if utf8.RuneCountInString(v.s) > v.n || strings.IndexFunc(v.s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
			return errors.New("品牌文字过长或含不可见字符")
		}
	}
	return nil
}

func DefaultProduct() Product { return Product{ID: "C2C", Title: "C2C 二手集市", Version: "1.0.0"} }

var productID = regexp.MustCompile("^(C2C|p-[a-f0-9]{16})$")
var version = regexp.MustCompile("^[0-9]{1,4}([.][0-9]{1,4}){1,3}(-[a-zA-Z0-9]{1,12})?$")
var title = regexp.MustCompile("^[\\p{L}\\p{N}][\\p{L}\\p{N} _().-]{0,31}$")

func (p Product) Validate() error {
	if err := p.Brand.Validate(); err != nil {
		return err
	}
	if p.Format != 0 && p.Format != PackageFormatLegacy && p.Format != PackageFormatCurrent {
		return errors.New("不支持的安装包格式版本")
	}
	if !productID.MatchString(p.ID) {
		return errors.New("项目标识无效")
	}
	if !title.MatchString(p.Title) || strings.TrimRight(p.Title, " .") != p.Title {
		return errors.New("名称限 1 至 32 个字符，请以文字或数字开头，可用空格、英文括号、点、横线和下划线")
	}
	if !version.MatchString(p.Version) {
		return errors.New("版本号可填写 1.0、1.0.0 或 1.0.0-beta1")
	}
	return nil
}
func readProduct(r io.Reader) (p Product, err error) {
	b, e := io.ReadAll(io.LimitReader(r, 2049))
	if e != nil || len(b) > 2048 || json.Unmarshal(b, &p) != nil {
		return p, errors.New("无法读取安装包的应用信息")
	}
	return p, p.Validate()
}
func PackageProduct(src string) (Product, error) {
	z, e := zip.OpenReader(src)
	if e != nil {
		return Product{}, e
	}
	defer z.Close()
	f, e := z.Open("product.json")
	if e != nil {
		return Product{}, e
	}
	defer f.Close()
	return readProduct(f)
}
func InstalledProduct(dir string) (Product, error) {
	f, e := os.Open(filepath.Join(dir, "product.json"))
	if os.IsNotExist(e) {
		return DefaultProduct(), nil
	} // RC1
	if e != nil {
		return Product{}, e
	}
	defer f.Close()
	return readProduct(f)
}

func InstalledLauncher(dir string) (string, error) {
	var found []string
	for _, name := range []string{LauncherCurrent, LauncherLegacy} {
		path := filepath.Join(dir, name)
		st, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !st.Mode().IsRegular() {
			return "", errors.New("启动器文件异常")
		}
		found = append(found, path)
	}
	if len(found) == 0 {
		return "", errors.New("未找到可执行启动器")
	}
	if len(found) > 1 {
		return "", errors.New("程序目录存在多个启动器")
	}
	return found[0], nil
}

func Demo(base string) string {
	clean := filepath.Join(base, "Windows-C2C/demo-guided")
	if st, err := os.Lstat(filepath.Join(clean, "manifest.json")); err == nil && st.Mode().IsRegular() {
		return clean
	}
	return filepath.Join(base, "Windows-C2C/demo")
}
