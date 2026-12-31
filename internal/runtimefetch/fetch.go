package runtimefetch

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runcask/internal/disk"
	"runcask/internal/jvm"
	"runcask/internal/stream"
	"runtime"
	"sort"
	"strings"
	"time"
)

// ErrNotInstalled indicates that an unpacked portable runtime directory does not exist yet.
var ErrNotInstalled = errors.New("运行库目录未安装")

const manifestFileName = ".runcask-manifest.json"

type dirManifest struct {
	ArchiveSHA256 string          `json:"archive_sha256"`
	Files         []manifestEntry `json:"files"`
}

type manifestEntry struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// Options controls where offline runtimes and portable tools are staged.
type Options struct {
	DepsDir       string // Defaults to P2A_DEPS or <Base>/Windows-C2C/deps
	RuntimesDir   string // Defaults to jvm.Cache()
	PortableDir   string // Defaults to jvm.Portable()
	BackupCorrupt bool   // If true, download+verify first, then rename mismatched target to *.corrupt-*
	Log           func(string)
}

func (o Options) log(msg string) {
	if o.Log != nil {
		o.Log(msg)
	}
}

func (o *Options) normalize(base string) {
	if o.DepsDir == "" {
		if env := os.Getenv("P2A_DEPS"); env != "" {
			o.DepsDir = env
		} else {
			o.DepsDir = filepath.Join(base, "Windows-C2C", "deps")
		}
	}
	if o.RuntimesDir == "" {
		o.RuntimesDir = jvm.Cache()
	}
	if o.PortableDir == "" {
		o.PortableDir = jvm.Portable()
	}
}

// SupportedItem reports whether item is handled by Prepare.
func SupportedItem(item string) bool {
	switch item {
	case "all", "jre.zip", "mysql.zip", "dotnet.zip", "win-x64-based-readytorun.zip",
		"jre8.zip", "jre21.zip", "jre25.zip",
		"gradle", "gradle9", "h2", "sqlite", "postgresql",
		"win-mysql-preview", "win-cache-preview":
		return true
	}
	return false
}

// Prepare ensures the requested offline runtime or portable build tool is present and
// SHA-256 verified. Existing mismatched files are never overwritten unless BackupCorrupt
// is set, in which case the new file is downloaded and verified FIRST before renaming
// the old file to *.corrupt-<timestamp>-<pid>.
func Prepare(ctx context.Context, base, item string, opts Options) error {
	opts.normalize(base)
	switch item {
	case "all":
		for _, spec := range winDepSpecs {
			if err := ensureArchiveFile(ctx, opts.DepsDir, spec, opts); err != nil {
				return err
			}
		}
		if runtime.GOOS == "windows" {
			if err := EnsureWinMySQLPreview(ctx, opts.DepsDir, opts.PortableDir, opts); err != nil {
				return err
			}
			if err := EnsureWinCachePreview(ctx, opts.DepsDir, opts.PortableDir, opts); err != nil {
				return err
			}
		}
		return nil
	case "jre.zip", "mysql.zip", "dotnet.zip", "win-x64-based-readytorun.zip":
		spec := findSpec(winDepSpecs, item)
		if err := ensureArchiveFile(ctx, opts.DepsDir, spec, opts); err != nil {
			return err
		}
		if runtime.GOOS == "windows" {
			switch item {
			case "mysql.zip":
				return EnsureWinMySQLPreview(ctx, opts.DepsDir, opts.PortableDir, opts)
			case "dotnet.zip", "win-x64-based-readytorun.zip":
				if hasValidFile(filepath.Join(opts.DepsDir, "dotnet.zip"), findSpec(winDepSpecs, "dotnet.zip").SHA256) &&
					hasValidFile(filepath.Join(opts.DepsDir, "win-x64-based-readytorun.zip"), findSpec(winDepSpecs, "win-x64-based-readytorun.zip").SHA256) {
					return EnsureWinCachePreview(ctx, opts.DepsDir, opts.PortableDir, opts)
				}
			}
		}
		return nil
	case "win-mysql-preview":
		if err := ensureArchiveFile(ctx, opts.DepsDir, findSpec(winDepSpecs, "mysql.zip"), opts); err != nil {
			return err
		}
		return EnsureWinMySQLPreview(ctx, opts.DepsDir, opts.PortableDir, opts)
	case "win-cache-preview":
		for _, n := range []string{"dotnet.zip", "win-x64-based-readytorun.zip"} {
			if err := ensureArchiveFile(ctx, opts.DepsDir, findSpec(winDepSpecs, n), opts); err != nil {
				return err
			}
		}
		return EnsureWinCachePreview(ctx, opts.DepsDir, opts.PortableDir, opts)
	case "jre8.zip", "jre21.zip", "jre25.zip":
		return ensureArchiveFile(ctx, opts.RuntimesDir, findSpec(extraWinJRESpecs, item), opts)
	case "h2":
		return ensureArchiveFile(ctx, opts.PortableDir, h2JDBCSpec, opts)
	case "sqlite":
		if err := ensureArchiveFile(ctx, opts.PortableDir, sqliteJDBCSpec, opts); err != nil {
			return err
		}
		return ensureArchiveFile(ctx, opts.PortableDir, slf4jAPISpec, opts)
	case "gradle":
		return ensureGradle(ctx, opts.PortableDir, gradle8Spec, opts)
	case "gradle9":
		return ensureGradle(ctx, opts.PortableDir, gradle9Spec, opts)
	case "postgresql":
		return ensurePostgreSQL(ctx, opts.PortableDir, opts)
	default:
		return fmt.Errorf("不支持的运行库组件 %s", item)
	}
}

func findSpec(list []artifactSpec, name string) artifactSpec {
	for _, s := range list {
		if s.Name == name {
			return s
		}
	}
	return artifactSpec{}
}

func sha256File(ctx context.Context, file string) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := stream.Copy(ctx, h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hasValidFile(file, wantSHA string) bool {
	st, err := os.Lstat(file)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	got, err := sha256File(context.Background(), file)
	return err == nil && got == wantSHA
}

func backupExisting(target string) (string, error) {
	stamp := time.Now().Format("20060102-150405")
	pid := os.Getpid()
	for n := 0; n < 1000; n++ {
		suffix := fmt.Sprintf(".corrupt-%s-%d", stamp, pid)
		if n > 0 {
			suffix = fmt.Sprintf(".corrupt-%s-%d-%d", stamp, pid, n)
		}
		cand := target + suffix
		if _, err := os.Lstat(cand); os.IsNotExist(err) {
			if err := os.Rename(target, cand); err != nil {
				return "", err
			}
			return cand, nil
		}
	}
	return "", errors.New("无法生成异常文件备份名")
}

type progressTracker struct {
	name      string
	total     int64
	written   int64
	started   time.Time
	lastEmit  time.Time
	minPeriod time.Duration
	emit      func(string)
}

func newProgressTracker(name string, total int64, emit func(string)) *progressTracker {
	now := time.Now()
	return &progressTracker{
		name:      name,
		total:     total,
		started:   now,
		lastEmit:  now,
		minPeriod: time.Second,
		emit:      emit,
	}
}

func formatDownloadProgress(name string, written, total int64, elapsed time.Duration) string {
	doneMiB := float64(written) / (1 << 20)
	speed := ""
	if secs := elapsed.Seconds(); secs >= 0.25 && written > 0 {
		speed = fmt.Sprintf("，%.1f MiB/s", doneMiB/secs)
	}
	if total > 0 {
		pct := min(100, int(written*100/total))
		totalMiB := float64(total) / (1 << 20)
		return fmt.Sprintf("正在下载 %s：%.1f / %.1f MiB（%d%%%s）", name, doneMiB, totalMiB, pct, speed)
	}
	return fmt.Sprintf("正在下载 %s：%.1f MiB%s", name, doneMiB, speed)
}

func (p *progressTracker) Write(b []byte) (int, error) {
	p.written += int64(len(b))
	if p.emit != nil {
		now := time.Now()
		if now.Sub(p.lastEmit) >= p.minPeriod {
			p.lastEmit = now
			p.emit(formatDownloadProgress(p.name, p.written, p.total, now.Sub(p.started)))
		}
	}
	return len(b), nil
}

func (p *progressTracker) Finish() {
	if p.emit != nil && p.written > 0 {
		p.emit(formatDownloadProgress(p.name, p.written, p.total, time.Since(p.started)))
	}
}

func downloadVerified(ctx context.Context, stageDir string, spec artifactSpec, logf func(string)) (string, error) {
	dst := filepath.Join(stageDir, spec.Name)
	// Support local offline mirror directory via P2A_DOWNLOADS.
	if mirror := os.Getenv("P2A_DOWNLOADS"); mirror != "" {
		urlBase := path.Base(spec.URL)
		for _, cand := range []string{filepath.Join(mirror, spec.Name), filepath.Join(mirror, urlBase)} {
			if st, err := os.Stat(cand); err == nil && st.Mode().IsRegular() {
				if err := copyFileContext(ctx, cand, dst); err != nil {
					return "", err
				}
				got, err := sha256File(ctx, dst)
				if err != nil || got != spec.SHA256 {
					_ = os.Remove(dst)
					return "", fmt.Errorf("校验失败，本地镜像 %s 摘要不匹配", spec.Name)
				}
				return dst, nil
			}
		}
	}

	client := &http.Client{
		Timeout: 15 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" {
				return errors.New("拒绝非 HTTPS 重定向")
			}
			if len(via) > 8 {
				return errors.New("重定向次数过多")
			}
			return nil
		},
	}

	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, spec.URL, nil)
		if err != nil {
			return "", err
		}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			time.Sleep(time.Duration(attempt+1) * time.Second)
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			time.Sleep(time.Duration(attempt+1) * time.Second)
			continue
		}
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
		if err != nil {
			resp.Body.Close()
			return "", err
		}
		h := sha256.New()
		prog := newProgressTracker(spec.Name, resp.ContentLength, logf)
		_, copyErr := stream.Copy(ctx, io.MultiWriter(f, h, prog), resp.Body)
		closeErr := errors.Join(resp.Body.Close(), f.Sync(), f.Close())
		if copyErr != nil || closeErr != nil {
			_ = os.Remove(dst)
			lastErr = errors.Join(copyErr, closeErr)
			time.Sleep(time.Duration(attempt+1) * time.Second)
			continue
		}
		prog.Finish()
		got := hex.EncodeToString(h.Sum(nil))
		if got != spec.SHA256 {
			_ = os.Remove(dst)
			return "", fmt.Errorf("校验失败，%s SHA-256 不匹配（未写入目标路径）", spec.Name)
		}
		return dst, nil
	}
	return "", fmt.Errorf("下载 %s 失败：%w", spec.Name, lastErr)
}

func copyFileContext(ctx context.Context, src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = stream.Copy(ctx, out, in)
	return errors.Join(err, out.Sync(), out.Close())
}

func ensureArchiveFile(ctx context.Context, dir string, spec artifactSpec, opts Options) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	target := filepath.Join(dir, spec.Name)
	hadCorrupt := false
	if st, err := os.Lstat(target); err == nil {
		if st.Mode().IsRegular() {
			if got, err := sha256File(ctx, target); err == nil && got == spec.SHA256 {
				opts.log("已就绪 " + target)
				return nil
			}
		}
		if !opts.BackupCorrupt {
			return fmt.Errorf("已有不同版本或异常文件，请保留并检查 %s（如需备份后重下请启用 --backup-corrupt）", target)
		}
		hadCorrupt = true
	} else if !os.IsNotExist(err) {
		return err
	}

	stage, err := os.MkdirTemp(dir, ".fetch-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	opts.log("正在下载并校验 " + spec.Name)
	staged, err := downloadVerified(ctx, stage, spec, opts.log)
	if err != nil {
		return err
	}
	if hadCorrupt {
		bak, err := backupExisting(target)
		if err != nil {
			return fmt.Errorf("备份异常文件失败：%w", err)
		}
		opts.log("已备份异常文件到 " + bak)
	}
	if err := disk.Rename(staged, target); err != nil {
		return err
	}
	opts.log("已就绪 " + target)
	return nil
}

func extractZipSafe(ctx context.Context, archivePath, destDir, stripPrefix string, skip func(string) bool) ([]manifestEntry, error) {
	z, err := zip.OpenReader(archivePath)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	if err := disk.CheckArchive(destDir, "解压 "+filepath.Base(archivePath), z.File, skip); err != nil {
		return nil, err
	}
	var entries []manifestEntry
	for _, f := range z.File {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if f.FileInfo().IsDir() {
			continue
		}
		name := f.Name
		if stripPrefix != "" {
			var ok bool
			name, ok = strings.CutPrefix(name, stripPrefix)
			if !ok {
				return nil, fmt.Errorf("压缩包前缀异常 %s", f.Name)
			}
		}
		rel, err := filepath.Localize(name)
		if err != nil || !filepath.IsLocal(rel) || !f.Mode().IsRegular() {
			return nil, fmt.Errorf("压缩包内含异常路径或非常规文件 %s", f.Name)
		}
		if skip != nil && skip(name) {
			continue
		}
		target := filepath.Join(destDir, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return nil, err
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		mode := os.FileMode(0600)
		if f.Mode()&0111 != 0 {
			mode = 0700
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			rc.Close()
			return nil, err
		}
		h := sha256.New()
		n, err := stream.Copy(ctx, io.MultiWriter(out, h), rc)
		rc.Close()
		if cerr := out.Close(); err != nil || cerr != nil {
			return nil, errors.Join(err, cerr)
		}
		entries = append(entries, manifestEntry{
			Path:   filepath.ToSlash(rel),
			Bytes:  n,
			SHA256: hex.EncodeToString(h.Sum(nil)),
		})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, nil
}

func collectDirManifest(ctx context.Context, dir string) ([]manifestEntry, error) {
	var entries []manifestEntry
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		slash := filepath.ToSlash(rel)
		if slash == ".verified" || slash == manifestFileName {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("运行库目录含异常链接：%s", slash)
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("运行库目录含非常规文件：%s", slash)
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		sum, err := sha256File(ctx, p)
		if err != nil {
			return err
		}
		entries = append(entries, manifestEntry{Path: slash, Bytes: st.Size(), SHA256: sum})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, nil
}

func writeDirVerification(dir, wantSHA string, entries []manifestEntry) error {
	if len(entries) == 0 {
		return errors.New("运行库解压结果为空")
	}
	raw, err := json.Marshal(dirManifest{ArchiveSHA256: wantSHA, Files: entries})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, manifestFileName), append(raw, '\n'), 0600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, ".verified"), []byte(wantSHA+"\n"), 0600)
}

func verifyUnpackedDir(ctx context.Context, dir, wantSHA string, requiredFiles []string, requireManifest bool) error {
	st, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return ErrNotInstalled
	}
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errors.New("运行库目录类型异常")
	}
	if wantSHA != "" {
		vst, verr := os.Lstat(filepath.Join(dir, ".verified"))
		if verr != nil || !vst.Mode().IsRegular() {
			return errors.New("运行库缺少校验标记")
		}
		b, err := os.ReadFile(filepath.Join(dir, ".verified"))
		if err != nil || strings.TrimSpace(string(b)) != wantSHA {
			return errors.New("运行库版本标记与官方清单不符")
		}
	}
	for _, req := range requiredFiles {
		rel, err := filepath.Localize(req)
		if err != nil || !filepath.IsLocal(rel) {
			return fmt.Errorf("运行库关键文件路径异常：%s", req)
		}
		fst, err := os.Lstat(filepath.Join(dir, rel))
		if os.IsNotExist(err) {
			return fmt.Errorf("运行库关键文件缺失：%s", req)
		}
		if err != nil || !fst.Mode().IsRegular() || fst.Size() == 0 {
			return fmt.Errorf("运行库关键文件损坏或为空：%s", req)
		}
	}
	manifestPath := filepath.Join(dir, manifestFileName)
	mst, merr := os.Lstat(manifestPath)
	if os.IsNotExist(merr) {
		if requireManifest {
			return errors.New("运行库缺少文件完整性清单，请备份异常目录后重新解压")
		}
		return nil
	}
	if merr != nil || !mst.Mode().IsRegular() || mst.Size() == 0 {
		return errors.New("运行库文件完整性清单异常")
	}
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return errors.New("无法读取运行库文件完整性清单")
	}
	var m dirManifest
	if err := json.Unmarshal(raw, &m); err != nil || len(m.Files) == 0 {
		return errors.New("运行库文件完整性清单格式损坏")
	}
	if wantSHA != "" && m.ArchiveSHA256 != wantSHA {
		return errors.New("运行库完整性清单摘要与官方版本不符")
	}
	covered := make(map[string]bool, len(m.Files))
	for _, entry := range m.Files {
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Localize(entry.Path)
		if err != nil || !filepath.IsLocal(rel) || len(entry.SHA256) != 64 || entry.Bytes < 0 {
			return fmt.Errorf("运行库清单含非法条目：%s", entry.Path)
		}
		full := filepath.Join(dir, rel)
		fst, err := os.Lstat(full)
		if os.IsNotExist(err) {
			return fmt.Errorf("运行库文件缺失：%s", entry.Path)
		}
		if err != nil || !fst.Mode().IsRegular() {
			return fmt.Errorf("运行库文件类型异常：%s", entry.Path)
		}
		if fst.Size() != entry.Bytes {
			return fmt.Errorf("运行库文件大小异常：%s", entry.Path)
		}
		got, err := sha256File(ctx, full)
		if err != nil || got != entry.SHA256 {
			return fmt.Errorf("运行库文件校验失败：%s", entry.Path)
		}
		covered[entry.Path] = true
	}
	for _, req := range requiredFiles {
		if !covered[req] {
			return fmt.Errorf("运行库清单缺少关键文件记录：%s", req)
		}
	}
	return nil
}

// VerifyUnpacked checks the unpacked portable runtime directory for item on the current OS.
// Returns nil when valid, ErrNotInstalled when absent, or a descriptive error when damaged.
func VerifyUnpacked(ctx context.Context, item, portableDir string) error {
	return VerifyUnpackedForOS(ctx, item, portableDir, runtime.GOOS)
}

// VerifyUnpackedForOS checks an unpacked portable runtime directory for a specific target OS.
func VerifyUnpackedForOS(ctx context.Context, item, portableDir, goos string) error {
	if portableDir == "" {
		portableDir = jvm.Portable()
	}
	switch item {
	case "win-mysql-preview":
		spec := findSpec(winDepSpecs, "mysql.zip")
		return verifyUnpackedDir(ctx, filepath.Join(portableDir, "mysql84"), spec.SHA256,
			[]string{"bin/mysqld.exe", "bin/mysql.exe"}, true)
	case "win-cache-preview":
		dotnetSpec := findSpec(winDepSpecs, "dotnet.zip")
		garnetSpec := findSpec(winDepSpecs, "win-x64-based-readytorun.zip")
		dErr := verifyUnpackedDir(ctx, filepath.Join(portableDir, "dotnet"), dotnetSpec.SHA256,
			[]string{"dotnet.exe"}, true)
		gErr := verifyUnpackedDir(ctx, filepath.Join(portableDir, "garnet"), garnetSpec.SHA256,
			[]string{"GarnetServer.exe", "lua54.dll", "Service/KeraLua.dll", "Service/runtimes/win-x64/native/lua54.dll"}, true)
		if dErr == nil && gErr == nil {
			return nil
		}
		if dErr != nil && !errors.Is(dErr, ErrNotInstalled) {
			return fmt.Errorf("dotnet 目录异常：%w", dErr)
		}
		if gErr != nil && !errors.Is(gErr, ErrNotInstalled) {
			return fmt.Errorf("garnet 目录异常：%w", gErr)
		}
		return ErrNotInstalled
	case "postgresql":
		if goos == "windows" {
			return verifyUnpackedDir(ctx, filepath.Join(portableDir, "pg17"), pgWinTxzSHA,
				[]string{"bin/postgres.exe", "bin/initdb.exe", "bin/pg_ctl.exe"}, true)
		}
		return verifyUnpackedDir(ctx, filepath.Join(portableDir, "pg17"), "",
			[]string{"bin/postgres", "bin/initdb", "bin/pg_ctl"}, false)
	case "gradle":
		req := "bin/gradle"
		if goos == "windows" {
			req = "bin/gradle.bat"
		}
		return verifyUnpackedDir(ctx, filepath.Join(portableDir, gradle8Spec.Name), gradle8Spec.SHA256,
			[]string{req}, goos == "windows")
	case "gradle9":
		req := "bin/gradle"
		if goos == "windows" {
			req = "bin/gradle.bat"
		}
		return verifyUnpackedDir(ctx, filepath.Join(portableDir, gradle9Spec.Name), gradle9Spec.SHA256,
			[]string{req}, goos == "windows")
	default:
		return fmt.Errorf("不支持的解压运行库组件 %s", item)
	}
}

func ensureGradle(ctx context.Context, portableDir string, spec artifactSpec, opts Options) error {
	if err := os.MkdirAll(portableDir, 0700); err != nil {
		return err
	}
	targetDir := filepath.Join(portableDir, spec.Name)
	checkBin := "bin/gradle"
	if runtime.GOOS == "windows" {
		checkBin = "bin/gradle.bat"
	}
	hadCorrupt := false
	if err := verifyUnpackedDir(ctx, targetDir, spec.SHA256, []string{checkBin}, runtime.GOOS == "windows"); err == nil {
		opts.log("已就绪 " + targetDir)
		return nil
	} else if !errors.Is(err, ErrNotInstalled) {
		if !opts.BackupCorrupt {
			return fmt.Errorf("已有不同版本或异常目录，请保留并检查 %s（%v）", targetDir, err)
		}
		hadCorrupt = true
	}

	stage, err := os.MkdirTemp(portableDir, ".fetch-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	opts.log("正在下载并校验 " + spec.Name)
	zipSpec := artifactSpec{Name: spec.Name + "-bin.zip", URL: spec.URL, SHA256: spec.SHA256}
	stagedZip, err := downloadVerified(ctx, stage, zipSpec, opts.log)
	if err != nil {
		return err
	}
	extracted := filepath.Join(stage, spec.Name)
	if err := os.MkdirAll(extracted, 0700); err != nil {
		return err
	}
	entries, err := extractZipSafe(ctx, stagedZip, extracted, spec.Prefix, nil)
	if err != nil {
		return err
	}
	if st, err := os.Stat(filepath.Join(extracted, filepath.FromSlash(checkBin))); err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return fmt.Errorf("解压后的 %s 缺少启动脚本", spec.Name)
	}
	if err := writeDirVerification(extracted, spec.SHA256, entries); err != nil {
		return err
	}
	if hadCorrupt {
		bak, err := backupExisting(targetDir)
		if err != nil {
			return err
		}
		opts.log("已备份异常目录到 " + bak)
	}
	if err := disk.Rename(extracted, targetDir); err != nil {
		return err
	}
	opts.log("已就绪 " + targetDir)
	return nil
}

func ensurePostgreSQL(ctx context.Context, portableDir string, opts Options) error {
	if err := ensureArchiveFile(ctx, portableDir, pgJDBCSpec, opts); err != nil {
		return err
	}
	// Ensure pg17-windows.txz
	txzPath := filepath.Join(portableDir, "pg17-windows.txz")
	needTxz := false
	hadCorruptTxz := false
	if st, err := os.Lstat(txzPath); os.IsNotExist(err) {
		needTxz = true
	} else if err != nil {
		return err
	} else if !st.Mode().IsRegular() || !hasValidFile(txzPath, pgWinTxzSHA) {
		if !opts.BackupCorrupt {
			return fmt.Errorf("已有异常文件，请保留并检查 %s（如需备份后重下请启用 --backup-corrupt）", txzPath)
		}
		needTxz = true
		hadCorruptTxz = true
	}

	if needTxz {
		stage, err := os.MkdirTemp(portableDir, ".fetch-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(stage)
		opts.log("正在下载并校验 PostgreSQL 17 Windows 运行库")
		jarPath, err := downloadVerified(ctx, stage, pgWinJarSpec, opts.log)
		if err != nil {
			return err
		}
		z, err := zip.OpenReader(jarPath)
		if err != nil {
			return err
		}
		stagedTxz := filepath.Join(stage, "pg17-windows.txz")
		extracted := false
		for _, f := range z.File {
			if strings.HasSuffix(strings.ToLower(f.Name), ".txz") && f.Mode().IsRegular() {
				rc, err := f.Open()
				if err != nil {
					z.Close()
					return err
				}
				out, err := os.OpenFile(stagedTxz, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
				if err != nil {
					rc.Close()
					z.Close()
					return err
				}
				_, err = stream.Copy(ctx, out, rc)
				rc.Close()
				err = errors.Join(err, out.Sync(), out.Close())
				if err != nil {
					z.Close()
					return err
				}
				extracted = true
				break
			}
		}
		z.Close()
		if !extracted {
			return errors.New("PostgreSQL 归档中未找到 .txz 文件")
		}
		if got, err := sha256File(ctx, stagedTxz); err != nil || got != pgWinTxzSHA {
			return errors.New("pg17-windows.txz 校验失败，未写入目标目录")
		}
		if hadCorruptTxz {
			bak, err := backupExisting(txzPath)
			if err != nil {
				return err
			}
			opts.log("已备份异常文件到 " + bak)
		}
		if err := disk.Rename(stagedTxz, txzPath); err != nil {
			return err
		}
		opts.log("已就绪 " + txzPath)
	}

	// On Windows, also unpack pg17-windows.txz into portable/pg17 for local preview & trial SQL!
	if runtime.GOOS == "windows" {
		pgDir := filepath.Join(portableDir, "pg17")
		pgBins := []string{"bin/postgres.exe", "bin/initdb.exe", "bin/pg_ctl.exe"}
		hadCorruptPG := false
		if err := verifyUnpackedDir(ctx, pgDir, pgWinTxzSHA, pgBins, true); err == nil {
			return nil
		} else if !errors.Is(err, ErrNotInstalled) {
			if !opts.BackupCorrupt {
				return fmt.Errorf("已有异常目录，请保留并检查 %s（%v）", pgDir, err)
			}
			hadCorruptPG = true
		}
		stage, err := os.MkdirTemp(portableDir, ".pg17-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(stage)
		tarExe := filepath.Join(os.Getenv("SYSTEMROOT"), "System32", "tar.exe")
		if err := exec.CommandContext(ctx, tarExe, "-xf", txzPath, "-C", stage).Run(); err != nil {
			return fmt.Errorf("解压本地 PostgreSQL 17 失败（需要 Windows 10/11 内置 tar.exe）：%w", err)
		}
		for _, exe := range pgBins {
			if st, err := os.Lstat(filepath.Join(stage, filepath.FromSlash(exe))); err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
				return fmt.Errorf("解压后的 PostgreSQL 缺少 %s", exe)
			}
		}
		entries, err := collectDirManifest(ctx, stage)
		if err != nil {
			return err
		}
		if err := writeDirVerification(stage, pgWinTxzSHA, entries); err != nil {
			return err
		}
		if hadCorruptPG {
			bak, err := backupExisting(pgDir)
			if err != nil {
				return err
			}
			opts.log("已备份异常目录到 " + bak)
		}
		if err := disk.Rename(stage, pgDir); err != nil {
			return err
		}
		opts.log("已就绪 " + pgDir)
	}
	return nil
}

// EnsureWinMySQLPreview unpacks the verified Windows mysql.zip into portableDir/mysql84
// so Windows builders can preview and trial-import MySQL projects without installing MySQL.
func EnsureWinMySQLPreview(ctx context.Context, depsDir, portableDir string, opts Options) error {
	spec := findSpec(winDepSpecs, "mysql.zip")
	src := filepath.Join(depsDir, spec.Name)
	if !hasValidFile(src, spec.SHA256) {
		return fmt.Errorf("缺少或校验异常：%s", src)
	}
	if err := os.MkdirAll(portableDir, 0700); err != nil {
		return err
	}
	target := filepath.Join(portableDir, "mysql84")
	hadCorrupt := false
	if err := verifyUnpackedDir(ctx, target, spec.SHA256, []string{"bin/mysqld.exe", "bin/mysql.exe"}, true); err == nil {
		return nil
	} else if !errors.Is(err, ErrNotInstalled) {
		if !opts.BackupCorrupt {
			return fmt.Errorf("已有异常目录，请保留并检查 %s（%v）", target, err)
		}
		hadCorrupt = true
	}
	stage, err := os.MkdirTemp(portableDir, ".mysql84-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	opts.log("正在解压本机便携 MySQL 8.4 预览运行库")
	entries, err := extractZipSafe(ctx, src, stage, spec.Prefix, func(n string) bool {
		return strings.HasSuffix(n, ".pdb") || strings.HasSuffix(n, ".lib")
	})
	if err != nil {
		return err
	}
	if err := writeDirVerification(stage, spec.SHA256, entries); err != nil {
		return err
	}
	if hadCorrupt {
		bak, err := backupExisting(target)
		if err != nil {
			return err
		}
		opts.log("已备份异常目录到 " + bak)
	}
	return disk.Rename(stage, target)
}

// EnsureWinCachePreview unpacks the verified Windows dotnet.zip and Garnet archive into
// portableDir/dotnet and portableDir/garnet for local Redis-compatible cache preview on Windows.
func EnsureWinCachePreview(ctx context.Context, depsDir, portableDir string, opts Options) error {
	for _, pair := range []struct {
		specName      string
		dirName       string
		requiredFiles []string
	}{
		{"dotnet.zip", "dotnet", []string{"dotnet.exe"}},
		{"win-x64-based-readytorun.zip", "garnet", []string{"GarnetServer.exe", "lua54.dll", "Service/KeraLua.dll", "Service/runtimes/win-x64/native/lua54.dll"}},
	} {
		spec := findSpec(winDepSpecs, pair.specName)
		src := filepath.Join(depsDir, spec.Name)
		if !hasValidFile(src, spec.SHA256) {
			return fmt.Errorf("缺少或校验异常：%s", src)
		}
		if err := os.MkdirAll(portableDir, 0700); err != nil {
			return err
		}
		target := filepath.Join(portableDir, pair.dirName)
		hadCorrupt := false
		if err := verifyUnpackedDir(ctx, target, spec.SHA256, pair.requiredFiles, true); err == nil {
			continue
		} else if !errors.Is(err, ErrNotInstalled) {
			if !opts.BackupCorrupt {
				return fmt.Errorf("已有异常目录，请保留并检查 %s（%v）", target, err)
			}
			hadCorrupt = true
		}
		stage, err := os.MkdirTemp(portableDir, "."+pair.dirName+"-")
		if err != nil {
			return err
		}
		opts.log("正在解压本机便携缓存组件 " + pair.dirName)
		entries, err := extractZipSafe(ctx, src, stage, spec.Prefix, func(n string) bool {
			return strings.HasSuffix(n, ".pdb") || strings.HasSuffix(n, ".lib")
		})
		if err == nil {
			err = writeDirVerification(stage, spec.SHA256, entries)
		}
		if err != nil {
			os.RemoveAll(stage)
			return err
		}
		if hadCorrupt {
			bak, berr := backupExisting(target)
			if berr != nil {
				os.RemoveAll(stage)
				return berr
			}
			opts.log("已备份异常目录到 " + bak)
		}
		if err := disk.Rename(stage, target); err != nil {
			os.RemoveAll(stage)
			return err
		}
	}
	return nil
}
