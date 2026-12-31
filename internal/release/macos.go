package release

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"debug/macho"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runcask/internal/artwork"
	"runcask/internal/audit"
	"runcask/internal/build"
	"runcask/internal/jvm"
	"runcask/internal/probe"
	"runcask/internal/stream"
	"runtime"
	"strings"
)

const macLauncherEntry = "Contents/MacOS/Runcask"

// HasMacLauncher reports whether a valid macOS Mach-O studio binary exists in bin.
func HasMacLauncher(bin string) bool {
	_, err := findMacLauncher(bin)
	return err == nil
}

func findMacLauncher(bin string) (string, error) {
	for _, name := range []string{"studio", "studio-darwin-arm64", "studio-darwin-amd64"} {
		cand := filepath.Join(bin, name)
		if checkMacLauncher(cand) == nil {
			return cand, nil
		}
	}
	return "", errors.New("未找到 macOS 启动器二进制（bin/studio 或 bin/studio-darwin-arm64），请先重新构建工作台")
}

func checkMacLauncher(path string) error {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return errors.New("macOS 启动器缺失或不是常规文件")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = macExecutable(f)
	return err
}

// A universal launcher may host a single-architecture JRE. At least one
// supported executable slice must be common to both binaries.
func macExecutable(r io.ReaderAt) (uint8, error) {
	var cpus uint8
	record := func(f *macho.File) {
		if f.Type != macho.TypeExec {
			return
		}
		switch f.Cpu {
		case macho.CpuArm64:
			cpus |= 1
		case macho.CpuAmd64:
			cpus |= 2
		}
	}
	if fat, err := macho.NewFatFile(r); err == nil {
		defer fat.Close()
		for _, arch := range fat.Arches {
			record(arch.File)
		}
	} else if single, err := macho.NewFile(r); err == nil {
		defer single.Close()
		record(single)
	}
	if cpus == 0 {
		return 0, errors.New("缺少可用的 macOS arm64 或 x86_64 Mach-O 可执行文件")
	}
	return cpus, nil
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func safeMacBundleName(title string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(title) {
		switch {
		case r == '/' || r == '\\' || r == ':' || r == 0 || r < 0x20:
			b.WriteByte('-')
		default:
			b.WriteRune(r)
		}
	}
	name := strings.Trim(strings.TrimSpace(b.String()), ".")
	if name == "" {
		return "RuncaskApp"
	}
	return name
}

func macInfoPlist(product Product) []byte {
	bundleID := "io.runcask.app." + strings.ToLower(product.ID)
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleName</key><string>` + xmlEscape(product.Title) + `</string>
<key>CFBundleDisplayName</key><string>` + xmlEscape(product.Title) + `</string>
<key>CFBundleIdentifier</key><string>` + xmlEscape(bundleID) + `</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleExecutable</key><string>Runcask</string>
<key>CFBundleIconFile</key><string>Runcask.icns</string>
<key>CFBundleShortVersionString</key><string>` + xmlEscape(product.Version) + `</string>
<key>CFBundleVersion</key><string>` + xmlEscape(product.Version) + `</string>
<key>LSMinimumSystemVersion</key><string>13.0</string>
<key>NSHighResolutionCapable</key><true/>
<key>NSAppTransportSecurity</key><dict><key>NSAllowsLocalNetworking</key><true/></dict>
</dict></plist>
`)
}

// PublishMacOS packages a validated build bundle into a standalone macOS .app.zip archive
// plus its sibling .sha256 checksum file. Works on both macOS and Windows builders using
// only the Go standard library.
func PublishMacOS(ctx context.Context, bin, bundle, dest string, product Product, icon, jreDir string, progress func(int, string)) error {
	if progress == nil {
		progress = func(int, string) {}
	}
	progress(1, "核对应用清单和 macOS 发布配置")
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := checkOutputName(dest, ".zip"); err != nil {
		return err
	}
	if err := product.Validate(); err != nil {
		return err
	}
	icns, err := artwork.ICNS(icon)
	if err != nil {
		return err
	}
	launcher, err := findMacLauncher(bin)
	if err != nil {
		return err
	}
	if err := probe.ValidateContext(ctx, bundle); err != nil {
		return err
	}
	if err := build.CheckSettings(bundle); err != nil {
		return err
	}
	project, err := build.ProjectAt(bundle)
	if err != nil {
		return err
	}
	showRuntimeNotes(project, progress)
	if project.Adapt != nil && !project.Adapt.C2C && product.ID == "C2C" {
		return errors.New("请添加独立项目，命令行请用 -id p- 加 16 位小写十六进制字符，避免覆盖 C2C")
	}
	risk, err := audit.Scan(ctx, bundle, false)
	if err != nil {
		return err
	}
	if err := risk.Check(); err != nil {
		return err
	}
	if _, err := os.Lstat(dest + ".sha256"); !os.IsNotExist(err) {
		return errors.New("校验文件已存在，禁止覆盖")
	}
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		return errors.New("安装包已存在，禁止覆盖")
	}

	if err := checkExportLocation(dest, bundle, jreDir); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(dest), ".macos-app-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()

	w := zip.NewWriter(f)
	appPrefix := safeMacBundleName(product.Title) + ".app/"

	writeBytes := func(rel string, data []byte, mode os.FileMode) error {
		fh := &zip.FileHeader{Name: appPrefix + rel, Method: zip.Deflate}
		fh.SetMode(mode)
		out, err := w.CreateHeader(fh)
		if err != nil {
			return err
		}
		_, err = out.Write(data)
		return err
	}
	writeFile := func(src, rel string, mode os.FileMode) error {
		fh := &zip.FileHeader{Name: appPrefix + rel, Method: packageMethod(rel)}
		fh.SetMode(mode)
		out, err := w.CreateHeader(fh)
		if err != nil {
			return err
		}
		return transfer(ctx, out, src)
	}

	progress(2, "写入 macOS 应用壳与图标资源")
	if err := writeBytes("Contents/Info.plist", macInfoPlist(product), 0644); err != nil {
		return err
	}
	if err := writeBytes("Contents/Resources/Runcask.icns", icns, 0644); err != nil {
		return err
	}
	metaProduct := product
	metaProduct.Format = PackageFormatCurrent
	metaBytes, err := json.Marshal(metaProduct)
	if err != nil {
		return err
	}
	if err := writeBytes("Contents/Resources/product.json", append(metaBytes, '\n'), 0644); err != nil {
		return err
	}
	if err := writeFile(launcher, macLauncherEntry, 0755); err != nil {
		return err
	}

	progress(3, "写入应用文件与初始数据")
	if err := filepath.WalkDir(bundle, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return errors.New("不接受链接")
		}
		if d.Name() == ".DS_Store" {
			return nil
		}
		rel, err := filepath.Rel(bundle, p)
		if err != nil {
			return err
		}
		mode := os.FileMode(0644)
		// Helpers launched by a script or a dependency must remain executable.
		// Do not copy write permissions or special mode bits from the source.
		if project.IsPython() || project.IsNode() {
			if info, e := d.Info(); e != nil {
				return e
			} else if info.Mode().Perm()&0100 != 0 {
				mode = 0755
			}
		}
		return writeFile(p, "Contents/Resources/app/"+filepath.ToSlash(rel), mode)
	}); err != nil {
		return err
	}

	if jreDir != "" && project.IsJava() {
		progress(3, "写入内嵌 macOS Java 运行库")
		if err := embedMacJRE(ctx, jreDir, project.JVM(), writeFile); err != nil {
			return err
		}
	}

	if err := w.Close(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}

	progress(4, "校验 macOS 应用包结构与启动器")
	if err := VerifyMacOSPackage(ctx, f.Name()); err != nil {
		return err
	}

	progress(5, "计算 SHA-256 并保存 macOS 应用包")
	sum, err := HashContext(ctx, f.Name())
	if err != nil {
		return err
	}
	side, err := os.CreateTemp(filepath.Dir(dest), ".digest-")
	if err != nil {
		return err
	}
	defer os.Remove(side.Name())
	_, err = fmt.Fprintf(side, "%s  %s\n", sum, filepath.Base(dest))
	if err = errors.Join(err, side.Close(), ctx.Err()); err != nil {
		return err
	}
	if err := os.Link(side.Name(), dest+".sha256"); err != nil {
		return err
	}
	if err := os.Link(f.Name(), dest); err != nil {
		_ = os.Remove(dest + ".sha256")
		return err
	}
	return nil
}

// MacJavaHome resolves the automatic "full" option. Never silently downgrade
// a full Java export to one that requires Java on the recipient's machine.
func MacJavaHome(bundle, fallback string) (string, error) {
	project, err := build.ProjectAt(bundle)
	if err != nil {
		return "", err
	}
	if !project.IsJava() {
		return "", nil
	}
	if runtime.GOOS != "darwin" {
		return "", errors.New("跨平台内嵌 Java 请使用 pack -target macos -mac-jre 指定 macOS 运行库")
	}
	home := jvm.Home(project.JVM(), fallback)
	if !jvm.Matches(home, project.JVM()) {
		return "", fmt.Errorf("请先安装 macOS Java %d 或取消携带完整运行库", project.JVM())
	}
	return home, nil
}

func embedMacJRE(ctx context.Context, jreDir string, version int, writeFile func(src, rel string, mode os.FileMode) error) error {
	base := jreDir
	if st, err := os.Stat(filepath.Join(jreDir, "Contents", "Home", "bin", "java")); err == nil && st.Mode().IsRegular() {
		base = filepath.Join(jreDir, "Contents", "Home")
	}
	base, err := filepath.EvalSymlinks(base)
	if err != nil {
		return err
	}
	if !jvm.Matches(base, version) {
		return fmt.Errorf("指定的 macOS 运行库不匹配，需要 Java %d", version)
	}
	if err := checkMacLauncher(filepath.Join(base, "bin", "java")); err != nil {
		return fmt.Errorf("macOS Java 运行库 bin/java 无效: %w", err)
	}
	return filepath.WalkDir(base, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(base, p)
		if err != nil {
			return err
		}
		slash := filepath.ToSlash(rel)
		if strings.HasPrefix(slash, "man/") || strings.HasPrefix(slash, "demo/") || strings.HasPrefix(slash, "jmods/") {
			return nil
		}
		mode := os.FileMode(0644)
		if strings.HasPrefix(slash, "bin/") || strings.HasSuffix(slash, "jspawnhelper") {
			mode = 0755
		}
		return writeFile(p, "Contents/Resources/runtime/java/"+slash, mode)
	})
}

// Keep the .app at archive root and use the same name rules for inspection and export.
func macArchivePath(name string) (string, string, error) {
	top, rel, ok := strings.Cut(name, "/")
	if !ok || !strings.HasSuffix(top, ".app") || len(top) <= 4 || !fs.ValidPath(name) || strings.ContainsAny(name, "\\\x00:") {
		return "", "", fmt.Errorf("macOS 应用包路径格式异常：%s", name)
	}
	return top + "/", rel, nil
}

// VerifyMacOSPackage validates the structure, Mach-O launcher, ICNS icon, Info.plist,
// product metadata, and embedded app manifest of a macOS .app.zip archive.
func VerifyMacOSPackage(ctx context.Context, archivePath string) error {
	z, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer z.Close()
	var (
		prefix               string
		hasPlist             bool
		hasICNS              bool
		launcherCPU, javaCPU uint8
		javaRelease          []byte
		runtimeFiles         = map[string]bool{}
		hasProduct           bool
		manifest             build.Report
	)
	seen := make(map[string]bool, len(z.File))
	payload := make(map[string]*zip.File)
	for _, f := range z.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		curPrefix, rel, err := macArchivePath(f.Name)
		if err != nil {
			return err
		}
		if prefix == "" {
			prefix = curPrefix
		} else if curPrefix != prefix {
			return errors.New("macOS 应用包内包含多个 .app 目录")
		}
		key := strings.ToLower(rel)
		if seen[key] || !f.Mode().IsRegular() {
			return fmt.Errorf("macOS 应用包包含重复路径或特殊文件 %s", rel)
		}
		seen[key] = true
		readAll := func(limit int64) ([]byte, error) {
			if f.UncompressedSize64 > uint64(limit) {
				return nil, errors.New("macOS 应用包元数据过大")
			}
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			var buf bytes.Buffer
			if _, err := stream.Copy(ctx, &buf, io.LimitReader(rc, limit+1)); err != nil {
				return nil, err
			}
			return buf.Bytes(), nil
		}
		switch rel {
		case "Contents/Info.plist":
			raw, err := readAll(64 << 10)
			if err != nil || !bytes.Contains(raw, []byte("<key>CFBundleExecutable</key><string>Runcask</string>")) {
				return errors.New("macOS 应用包 Info.plist 无效")
			}
			hasPlist = true
		case "Contents/Resources/Runcask.icns":
			raw, err := readAll(32 << 20)
			if err != nil || len(raw) < 8 || string(raw[:4]) != "icns" {
				return errors.New("macOS 应用包图标文件无效")
			}
			hasICNS = true
		case macLauncherEntry:
			if f.Mode()&0111 == 0 {
				return errors.New("macOS 启动器缺少可执行权限位")
			}
			raw, err := readAll(64 << 20)
			if err != nil {
				return err
			}
			launcherCPU, err = macExecutable(bytes.NewReader(raw))
			if err != nil {
				return err
			}
		case "Contents/Resources/product.json":
			raw, err := readAll(64 << 10)
			if err != nil {
				return err
			}
			var p Product
			if json.Unmarshal(raw, &p) != nil || p.Validate() != nil {
				return errors.New("macOS 应用包 product.json 无效")
			}
			hasProduct = true
		case "Contents/Resources/app/manifest.json":
			raw, err := readAll(64 << 20)
			if err != nil {
				return err
			}
			manifest, err = build.ParseManifest(raw)
			if err != nil {
				return err
			}
		default:
			if file, ok := strings.CutPrefix(rel, "Contents/Resources/runtime/java/"); ok {
				runtimeFiles[file] = f.UncompressedSize64 > 0
				switch file {
				case "bin/java":
					if f.Mode()&0111 == 0 {
						return errors.New("内嵌 Java 缺少可执行权限")
					}
					raw, err := readAll(16 << 20)
					if err != nil {
						return err
					}
					javaCPU, err = macExecutable(bytes.NewReader(raw))
					if err != nil {
						return fmt.Errorf("内嵌 Java 无效: %w", err)
					}
				case "release":
					javaRelease, err = readAll(1 << 20)
					if err != nil {
						return err
					}
				}
			}
			if file, ok := strings.CutPrefix(rel, "Contents/Resources/app/"); ok {
				payload[file] = f
			}
		}
	}
	if !hasPlist || !hasICNS || launcherCPU == 0 || !hasProduct || len(manifest.Files) == 0 {
		return errors.New("macOS 应用包结构不完整")
	}
	if len(runtimeFiles) > 0 {
		v := manifest.Project.JVM()
		if !manifest.Project.IsJava() || !jvm.ReleaseMatches(javaRelease, v) || javaCPU&launcherCPU == 0 {
			return errors.New("内嵌 Java 版本或架构与应用不匹配")
		}
		complete := runtimeFiles["lib/server/libjvm.dylib"] && runtimeFiles["lib/modules"]
		if v == 8 {
			complete = (runtimeFiles["lib/server/libjvm.dylib"] && runtimeFiles["lib/rt.jar"]) || (runtimeFiles["jre/lib/server/libjvm.dylib"] && runtimeFiles["jre/lib/rt.jar"])
		}
		if !complete {
			return errors.New("内嵌 macOS Java 缺少虚拟机或核心类库")
		}
	}
	for _, want := range manifest.Files {
		if err := ctx.Err(); err != nil {
			return err
		}
		f := payload[want.Path]
		if f == nil || want.Bytes < 0 || f.UncompressedSize64 != uint64(want.Bytes) {
			return fmt.Errorf("HASH macOS 应用文件缺失或大小不符 %s", want.Path)
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		h := sha256.New()
		n, err := stream.Copy(ctx, h, rc)
		err = errors.Join(err, rc.Close())
		if err != nil {
			return err
		}
		if n != want.Bytes || fmt.Sprintf("%x", h.Sum(nil)) != want.SHA256 {
			return fmt.Errorf("HASH macOS 应用文件不符 %s", want.Path)
		}
		delete(payload, want.Path)
	}
	if len(payload) != 0 {
		return errors.New("HASH macOS 应用包有未登记文件")
	}
	return nil
}

// MacOSPackageProduct reads and validates product.json from a standalone macOS .app.zip archive.
func MacOSPackageProduct(archivePath string) (Product, error) {
	var p Product
	z, err := zip.OpenReader(archivePath)
	if err != nil {
		return p, err
	}
	defer z.Close()
	var prefix string
	found := false
	for _, f := range z.File {
		cur, _, err := macArchivePath(f.Name)
		if err != nil || !f.Mode().IsRegular() {
			return p, errors.New("不是有效的 macOS 应用包")
		}
		if prefix == "" {
			prefix = cur
		} else if cur != prefix {
			return p, errors.New("macOS 应用包内包含多个 .app 目录")
		}
		if f.Name[len(prefix):] == "Contents/Resources/product.json" {
			if found {
				return p, errors.New("macOS 应用包包含重复的 product.json")
			}
			rc, err := f.Open()
			if err != nil {
				return p, err
			}
			raw, err := io.ReadAll(io.LimitReader(rc, 64<<10))
			rc.Close()
			if err != nil {
				return p, err
			}
			if err := json.Unmarshal(raw, &p); err != nil || p.Validate() != nil {
				return p, errors.New("macOS 应用包 product.json 无效")
			}
			found = true
		}
	}
	if !found {
		return p, errors.New("macOS 应用包缺少 product.json")
	}
	return p, nil
}
