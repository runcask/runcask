package release

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"debug/pe"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runcask/internal/artwork"
	"runcask/internal/audit"
	"runcask/internal/build"
	"runcask/internal/detect"
	"runcask/internal/disk"
	"runcask/internal/jvm"
	"runcask/internal/probe"
	"runcask/internal/stream"
	"strings"
)

func hash(file string) (string, error) { return HashContext(context.Background(), file) }
func HashContext(ctx context.Context, file string) (string, error) {
	f, e := os.Open(file)
	if e != nil {
		return "", e
	}
	defer f.Close()
	h := sha256.New()
	_, e = stream.Copy(ctx, h, f)
	return hex.EncodeToString(h.Sum(nil)), e
}
func transfer(ctx context.Context, dst io.Writer, src string) error {
	f, e := os.Open(src)
	if e != nil {
		return e
	}
	defer f.Close()
	_, e = stream.Copy(ctx, dst, f)
	return e
}

func checkOutputName(dest, extension string) error {
	name := filepath.Base(dest)
	if !strings.EqualFold(filepath.Ext(name), extension) || len(name) <= len(extension) || strings.ContainsAny(name, "\r\n\x00") || name != strings.TrimSpace(name) {
		return fmt.Errorf("请填写以 %s 结尾的有效输出文件名", extension)
	}
	return nil
}

// A package writer must never walk its own growing temporary file. Compare
// directory identities, including when a parent is a symlink or case alias.
func checkExportLocation(dest string, roots ...string) error {
	dir, err := filepath.Abs(filepath.Dir(dest))
	if err != nil {
		return err
	}
	for {
		_, err = os.Stat(dir)
		if err == nil {
			break
		}
		if !os.IsNotExist(err) || filepath.Dir(dir) == dir {
			return err
		}
		dir = filepath.Dir(dir)
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	for _, root := range roots {
		if root == "" {
			continue
		}
		info, err := os.Stat(root)
		if err != nil {
			return err
		}
		for p := dir; ; p = filepath.Dir(p) {
			parent, err := os.Stat(p)
			if err != nil {
				return err
			}
			if os.SameFile(info, parent) {
				return errors.New("请将导出文件放在应用构建目录和运行库目录之外")
			}
			if p == filepath.Dir(p) {
				break
			}
		}
	}
	return nil
}
func Pack(bin, bundle, deps, dest string) error {
	return Publish(bin, bundle, deps, dest, DefaultProduct(), "", nil)
}
func showRuntimeNotes(project detect.Project, progress func(int, string)) {
	for _, note := range project.Findings {
		if note.Code == "NATIVE_MODULES" {
			progress(1, note.Message)
		}
	}
}

func Publish(bin, bundle, deps, dest string, product Product, icon string, progress func(int, string)) error {
	return PublishMode(bin, bundle, deps, dest, product, icon, false, progress)
}
func PublishMode(bin, bundle, deps, dest string, product Product, icon string, full bool, progress func(int, string)) error {
	return PublishContext(context.Background(), bin, bundle, deps, dest, product, icon, full, progress)
}
func PublishContext(ctx context.Context, bin, bundle, deps, dest string, product Product, icon string, full bool, progress func(int, string)) error {
	return PublishWithSigning(ctx, bin, bundle, deps, dest, product, icon, full, false, progress)
}
func PublishWithSigning(ctx context.Context, bin, bundle, deps, dest string, product Product, icon string, full, sign bool, progress func(int, string)) error {
	if err := checkOutputName(dest, ".exe"); err != nil {
		return err
	}
	var signing signer
	if sign {
		var err error
		signing, err = loadSigner()
		if err != nil {
			return err
		}
	}
	if progress == nil {
		progress = func(int, string) {}
	}
	progress(1, "核对应用清单和发布配置")
	if err := ctx.Err(); err != nil {
		return err
	}
	if e := product.Validate(); e != nil {
		return e
	}
	ico, e := artwork.ICO(icon)
	if e != nil {
		return e
	}
	if e := checkLauncher(filepath.Join(bin, "setup-stub.exe")); e != nil {
		return e
	}

	if e := probe.ValidateContext(ctx, bundle); e != nil {
		return e
	}
	project, e := build.ProjectAt(bundle)
	if e != nil {
		return e
	}
	showRuntimeNotes(project, progress)
	if project.Adapt != nil && !project.Adapt.C2C && product.ID == "C2C" {
		return errors.New("请添加独立项目，命令行请用 -id p- 加 16 位小写十六进制字符，避免覆盖 C2C")
	}
	risk, err := audit.Scan(ctx, bundle, false)
	if err != nil {
		return err
	}
	if err = risk.Check(); err != nil {
		return err
	}
	if e := build.CheckSettings(bundle); e != nil {
		return e
	}
	if _, e := os.Lstat(dest + ".sha256"); !os.IsNotExist(e) {
		return errors.New("校验文件已存在，禁止覆盖")
	}
	if _, e := os.Lstat(dest); !os.IsNotExist(e) {
		return errors.New("安装包已存在，禁止覆盖")
	}
	if err := checkExportLocation(dest, bundle); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return err
	}
	budget := Measure(bin, deps, bundle, filepath.Dir(dest), project, full)
	if sign {
		budget.Peak += budget.Bytes + 32<<20
	}
	if e = budget.Check(); e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(dest), ".setup-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if e = transfer(ctx, f, filepath.Join(bin, "setup-stub.exe")); e != nil {
		return e
	}
	off, e := f.Seek(0, 1)
	if e != nil {
		return e
	}
	w := zip.NewWriter(f)
	w.SetOffset(off)
	progress(2, "写入应用信息和 Windows 运行库")
	if err := ctx.Err(); err != nil {
		return err
	}
	meta, e := w.Create("product.json")
	if e != nil {
		return e
	}
	metaProduct := product
	metaProduct.Format = PackageFormatCurrent
	if e = json.NewEncoder(meta).Encode(metaProduct); e != nil {
		return e
	}
	asset, e := w.Create("product.ico")
	if e != nil {
		return e
	}
	if _, e = asset.Write(ico); e != nil {
		return e
	}
	add := func(src, entry string) error {
		out, e := w.CreateHeader(&zip.FileHeader{Name: entry, Method: packageMethod(entry)})
		if e != nil {
			return e
		}
		return transfer(ctx, out, src)
	}
	launcher := filepath.Join(bin, "studio.exe")
	var signingDir string
	if sign {
		progress(2, "签名并校验 Windows 启动器")
		signingDir, e = os.MkdirTemp(filepath.Dir(dest), ".sign-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(signingDir)
		target := filepath.Join(signingDir, "launcher.exe")
		if e = signing.apply(ctx, launcher, target); e != nil {
			return e
		}
		launcher = target
	}
	if e = add(launcher, LauncherCurrent); e != nil {
		return e
	}
	if project.IsJava() {
		jre := jvm.Windows(deps, project.JVM())
		if e = add(jre, "deps/"+filepath.Base(jre)); e != nil {
			return e
		}
	}
	if project.PostgreSQL() {
		if e = addPostgres(ctx, add); e != nil {
			return e
		}
	}
	var names []string
	if full {
		names = append(names, "mysql.zip")
	} else if project.MySQL() {
		out, err := w.CreateHeader(&zip.FileHeader{Name: "deps/mysql-lite.zip", Method: zip.Store})
		if err != nil {
			return err
		}
		if err = probe.SlimContext(ctx, filepath.Join(deps, "mysql.zip"), out); err != nil {
			return err
		}
	}
	if full || project.Adapt == nil || project.Redis {
		names = append(names, "win-x64-based-readytorun.zip", "dotnet.zip")
	}
	for _, n := range names {
		if e = add(filepath.Join(deps, n), "deps/"+n); e != nil {
			return e
		}
	}
	progress(3, "写入应用与初始数据")
	if err := ctx.Err(); err != nil {
		return err
	}
	e = filepath.WalkDir(bundle, func(p string, d fs.DirEntry, e error) error {
		if e != nil || d.IsDir() {
			return e
		}
		rel, e := filepath.Rel(bundle, p)
		if e != nil {
			return e
		}
		if !d.Type().IsRegular() {
			return errors.New("不接受链接")
		}
		if d.Name() == ".DS_Store" {
			return nil
		}
		return add(p, "app/"+filepath.ToSlash(rel))
	})
	if e != nil {
		return e
	}
	if e = w.Close(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	artifact := f.Name()
	if sign {
		progress(4, "签名并校验最终安装包")
		artifact = filepath.Join(signingDir, "installer.exe")
		if e = signing.apply(ctx, f.Name(), artifact); e != nil {
			return e
		}
	}
	// Exercise the very same extractor, runtime checks and PE checks that run during installation.
	tmp, e := os.MkdirTemp(filepath.Dir(dest), ".trial-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(tmp)
	progress(4, "试解压并检查离线组件")
	if err := ctx.Err(); err != nil {
		return err
	}
	if e = expandContext(ctx, artifact, tmp); e != nil {
		return e
	}
	progress(5, "计算 SHA-256 并保存安装包")
	if err := ctx.Err(); err != nil {
		return err
	}
	sum, e := HashContext(ctx, artifact)
	if e != nil {
		return e
	}
	// Hard links prevent a competing export from replacing a completed pair.
	side, e := os.CreateTemp(filepath.Dir(dest), ".digest-")
	if e != nil {
		return e
	}
	defer os.Remove(side.Name())
	_, e = fmt.Fprintf(side, "%s  %s\n", sum, filepath.Base(dest))
	if e = errors.Join(e, side.Close()); e != nil {
		return e
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	// Complete the pair once publication starts.
	if e = os.Link(side.Name(), dest+".sha256"); e != nil {
		return e
	}
	if e = os.Link(artifact, dest); e != nil {
		os.Remove(dest + ".sha256")
		return e
	}
	return nil
}
func Expand(src, out string) error { return expandContext(context.Background(), src, out) }
func expandContext(ctx context.Context, src, out string) error {
	z, e := zip.OpenReader(src)
	if e != nil {
		return e
	}
	defer z.Close()
	if e = disk.CheckArchive(out, "解开安装包", z.File, nil); e != nil {
		return e
	}
	launcherName := ""
	for _, f := range z.File {
		if e := ctx.Err(); e != nil {
			return e
		}
		isLauncher := f.Name == LauncherCurrent || f.Name == LauncherLegacy
		if !(strings.HasPrefix(f.Name, "app/") || strings.HasPrefix(f.Name, "deps/") || isLauncher || f.Name == "product.json" || f.Name == "product.ico") {
			return errors.New("未知文件")
		}
		if isLauncher {
			if launcherName != "" {
				return errors.New("安装包包含多个启动器")
			}
			launcherName = f.Name
		}
		n, e := filepath.Localize(f.Name)
		if e != nil || !filepath.IsLocal(n) {
			return errors.New("非法路径")
		}
		dest := filepath.Join(out, n)
		if e = os.MkdirAll(filepath.Dir(dest), 0700); e != nil {
			return e
		}
		in, e := f.Open()
		if e != nil {
			return e
		}
		target, e := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
		if e != nil {
			in.Close()
			return e
		}
		_, e = stream.Copy(ctx, target, in)
		in.Close()
		err := target.Close()
		if e != nil {
			return e
		}
		if err != nil {
			return err
		}
	}
	if launcherName == "" {
		return errors.New("安装包缺少启动器")
	}
	prod, e := InstalledProduct(out)
	if e != nil {
		return e
	}
	if prod.Format == PackageFormatCurrent && launcherName != LauncherCurrent || prod.Format == PackageFormatLegacy && launcherName != LauncherLegacy {
		return errors.New("安装包格式版本与启动器不匹配")
	}
	if e = checkLauncher(filepath.Join(out, launcherName)); e != nil {
		return e
	}
	if e = probe.ValidateContext(ctx, filepath.Join(out, "app")); e != nil {
		return e
	}
	risk, err := audit.Scan(ctx, filepath.Join(out, "app"), false)
	if err != nil {
		return err
	}
	if err = risk.Check(); err != nil {
		return err
	}
	if e = build.CheckSettings(filepath.Join(out, "app")); e != nil {
		return e
	}
	rt := filepath.Join(out, "runtime")
	if e = os.Mkdir(rt, 0700); e != nil {
		return e
	}
	project, e := build.ProjectAt(filepath.Join(out, "app"))
	if e != nil {
		return e
	}
	if e = probe.UnpackOptionalJavaContext(ctx, filepath.Join(out, "deps"), rt, &probe.Config{}, project.IsJava(), project.MySQL(), project.Adapt == nil || project.Redis, project.JVM()); e != nil {
		return e
	}
	if project.PostgreSQL() {
		if e = unpackPostgres(ctx, out); e != nil {
			return e
		}
	}
	return os.RemoveAll(filepath.Join(out, "deps"))
}
func checkLauncher(path string) error {
	exe, e := pe.Open(path)
	if e != nil {
		return e
	}
	defer exe.Close()
	if exe.Machine != pe.IMAGE_FILE_MACHINE_AMD64 {
		return errors.New("Windows 程序架构错误")
	}
	return nil
}
func moveProgram(from, to string) error { return disk.Rename(from, to) }
func Install(src, root string) error    { return install(src, root, nil) }

// InstallUpdate requires the previously verified installation to still be intact under the installer lock.
func InstallUpdate(src, root string, prior Product) error { return install(src, root, &prior) }
func install(src, root string, expected *Product) error {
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
	if expected != nil {
		dir := filepath.Join(root, "program")
		current, err := InstalledProduct(dir)
		if err != nil || current != *expected {
			return errors.New("当前版本已变化，请重新检查更新")
		}
		next, err := PackageProduct(src)
		if err != nil || next.ID != current.ID {
			return errors.New("更新项目不匹配")
		}
		old, err := os.ReadFile(filepath.Join(dir, receipt))
		if err != nil {
			return err
		}
		actual, err := programDigest(dir)
		if err != nil || actual != string(old) {
			return errors.New("程序目录已修改，已暂停自动更新并保留文件")
		}
	}
	tmp, e := os.MkdirTemp(root, ".install-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(tmp)
	if e = Expand(src, tmp); e != nil {
		return fmt.Errorf("解包校验失败 %w", e)
	}
	if e = recordProgram(tmp); e != nil {
		return e
	}
	if e = probe.BeforeUpgrade(root, filepath.Join(tmp, "app")); e != nil {
		return e
	}
	app := filepath.Join(root, "program")
	prior := tmp + "-previous"
	if _, e = os.Stat(app); e == nil {
		if e = moveProgram(app, prior); e != nil {
			return e
		}
	}
	if e = moveProgram(tmp, app); e != nil {
		if _, old := os.Stat(prior); old == nil {
			return errors.Join(e, moveProgram(prior, app))
		}
		return e
	}
	// Only dispose of a complete, unmodified former installation.
	if expectedSum, err := os.ReadFile(filepath.Join(prior, receipt)); err == nil {
		if actual, err := programDigest(prior); err == nil && actual == string(expectedSum) {
			_ = os.RemoveAll(prior)
		}
	}
	return nil
}
