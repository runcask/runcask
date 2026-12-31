package build

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runcask/internal/detect"
	"runcask/internal/stream"
	"strings"
)

type Entry struct {
	Path, SHA256 string
	Bytes        int64
}

func digest(ctx context.Context, name string, display string) (Entry, error) {
	f, e := os.Open(name)
	if e != nil {
		return Entry{}, e
	}
	defer f.Close()
	h := sha256.New()
	n, e := stream.Copy(ctx, h, f)
	return Entry{display, fmt.Sprintf("%x", h.Sum(nil)), n}, e
}

// Inputs are copied, never linked. All destinations are inside a fresh private workspace.
func copyOne(ctx context.Context, src, dst string) error {
	fi, e := os.Lstat(src)
	if e != nil || !fi.Mode().IsRegular() {
		return fmt.Errorf("需要普通文件 %s", src)
	}
	in, e := os.Open(src)
	if e != nil {
		return e
	}
	defer in.Close()
	if e = os.MkdirAll(filepath.Dir(dst), 0700); e != nil {
		return e
	}
	mode := fs.FileMode(0600)
	if fi.Mode().Perm()&0100 != 0 {
		mode = 0700
	}
	out, e := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if e != nil {
		return e
	}
	_, e = stream.Copy(ctx, out, in)
	return errors.Join(e, out.Close())
}
func inSourceDir(rel string) bool {
	parent := filepath.ToSlash(filepath.Dir(rel))
	return parent == "src" || strings.HasPrefix(parent, "src/") || strings.Contains("/"+parent+"/", "/src/")
}

// Private package manager settings can be needed at build time but must not
// travel with the application. SQLite sidecars can contain the latest writes.
func privatePackageConfig(name string) bool {
	name = strings.ToLower(name)
	switch name {
	case ".npmrc", ".yarnrc", ".yarnrc.yml", ".pnpmfile.cjs", ".pypirc", ".netrc", "_netrc", "pip.ini", "pip.conf", ".node_repl_history", ".python_history":
		return true
	}
	return strings.HasPrefix(name, ".env") && name != ".env.example" && name != ".env.sample"
}
func localDatabaseFile(name string) bool {
	name = strings.ToLower(name)
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		name = strings.TrimSuffix(name, suffix)
	}
	switch filepath.Ext(name) {
	case ".sqlite", ".sqlite3", ".db", ".db3":
		return true
	}
	return false
}

func copyTree(ctx context.Context, src, dst string, source bool) error {
	return copyTreeForEntry(ctx, src, dst, source, "", false)
}

// A backend without a build step can intentionally run dist/main.js or
// build/server.js. Preserve that output tree, including its sibling imports.
func copyTreeForEntry(ctx context.Context, src, dst string, source bool, entry string, node bool) error {
	return filepath.WalkDir(src, func(f string, d fs.DirEntry, err error) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if err != nil {
			return err
		}
		rel, e := filepath.Rel(src, f)
		if e != nil {
			return e
		}
		name := d.Name()
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("不复制符号链接 %s", rel)
		}
		if d.IsDir() {
			switch name {
			case ".gradle", ".git", ".idea", "node_modules", ".venv", "venv", ".cache", "__pycache__", ".pytest_cache", ".mypy_cache", ".ruff_cache", ".next", ".nuxt":
				if source {
					return filepath.SkipDir
				}
				if name == ".git" || name == "node_modules" {
					return fmt.Errorf("产物含不应交付的目录 %s", rel)
				}
			case "build", "target", "dist", "logs":
				if source && rel != "." && !inSourceDir(rel) && !strings.HasPrefix(entry, filepath.ToSlash(rel)+"/") {
					// A local package may publish only its compiled entrypoints.
					// Preserve these in nested packages, never the root's stale output.
					if node && filepath.Dir(rel) != "." && (name == "dist" || name == "build") {
						info, statErr := os.Lstat(filepath.Join(filepath.Dir(f), "package.json"))
						if statErr == nil && info.Mode().IsRegular() {
							return nil
						}
					}
					return filepath.SkipDir
				}
			}
			return nil
		}
		if name == ".DS_Store" || strings.HasPrefix(name, "._") || (source && (strings.HasSuffix(name, ".pyc") || strings.HasSuffix(name, ".pyo"))) {
			return nil
		}
		if source && strings.HasPrefix(name, ".env") && rel != ".env.production" {
			return nil
		}
		if !source {
			base := strings.ToLower(name)
			switch strings.ToLower(filepath.Ext(name)) {
			case ".java", ".kt", ".jar", ".war", ".class", ".sql", ".p12", ".pem", ".key", ".jks", ".properties", ".gradle", ".kts", ".py", ".pyc", ".pyo", ".pfx", ".keystore":
				return fmt.Errorf("WEB_PRIVATE 静态页面包含源码、数据库或配置文件 %s，请改选编译后的前端目录", rel)
			}
			if privatePackageConfig(base) || localDatabaseFile(base) || base == "pom.xml" || base == "application.yml" || base == "application.yaml" {
				return fmt.Errorf("WEB_PRIVATE 不能交付 %s", rel)
			}
		}
		if !source && strings.HasPrefix(name, ".env") {
			return fmt.Errorf("需检查额外环境文件 %s", rel)
		}
		return copyOne(ctx, f, filepath.Join(dst, rel))
	})
}
func stage(root, tmp string) error { return stageContext(context.Background(), root, tmp) }
func stageContext(ctx context.Context, root, tmp string) error {
	for _, name := range []string{"backend", "frontend"} {
		if e := copyTree(ctx, filepath.Join(root, name), filepath.Join(tmp, name), true); e != nil {
			return e
		}
	}
	return nil
}

var ref = regexp.MustCompile(`(?i)<(?:script|link|img)\b[^>]*?\s(?:src|href)\s*=\s*["']([^"']+)["']`)

func checkWeb(dir string) error {
	r, e := os.OpenRoot(dir)
	if e != nil {
		return e
	}
	defer r.Close()
	html, e := r.ReadFile("index.html")
	if e != nil || len(html) == 0 {
		return errors.New("WEB_ENTRY 缺少 index.html")
	}
	js := false
	for _, m := range ref.FindAllSubmatch(html, -1) {
		u := string(m[1])
		if strings.HasPrefix(u, "data:") {
			continue
		}
		if strings.Contains(u, ":") || strings.HasPrefix(u, "//") {
			return errors.New("WEB_EXTERNAL 首页依赖外部资源")
		}
		u = strings.Split(strings.Split(u, "?")[0], "#")[0]
		name := strings.TrimPrefix(strings.TrimPrefix(u, "/"), "./")
		if !fs.ValidPath(name) {
			return errors.New("WEB_PATH 无效资源路径")
		}
		fi, err := r.Stat(name)
		if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
			return fmt.Errorf("WEB_ASSET 缺少 %s", name)
		}
		if strings.HasSuffix(name, ".js") {
			js = true
		}
	}
	if !js {
		return errors.New("WEB_JS 未找到前端脚本入口")
	}
	return nil
}
func checkJar(file string) (string, error) {
	z, e := zip.OpenReader(file)
	if e != nil {
		return "", e
	}
	defer z.Close()
	f, e := z.Open("META-INF/MANIFEST.MF")
	if e != nil {
		return "", e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 1<<20))
	if e != nil {
		return "", e
	}
	fields := map[string]string{}
	for _, l := range strings.Split(strings.ReplaceAll(string(b), "\r", ""), "\n") {
		k, v, ok := strings.Cut(l, ": ")
		if ok {
			fields[k] = v
		}
	}
	start := fields["Start-Class"]
	if fields["Main-Class"] == "" || start == "" {
		return "", errors.New("缺少 Boot 启动类")
	}
	class := "BOOT-INF/classes/" + strings.ReplaceAll(start, ".", "/") + ".class"
	if _, e := fs.Stat(&z.Reader, class); e != nil {
		return "", e
	}
	return start, nil
}
func assemble(ctx context.Context, src, out string, p detect.Project) (string, error) {
	web := filepath.Join(src, "frontend", "dist")
	if err := checkWeb(web); err != nil {
		return "", err
	}
	if err := copyTree(ctx, web, filepath.Join(out, "web"), false); err != nil {
		return "", err
	}
	target := filepath.Join(src, "backend", p.Module, "target")
	jars, err := os.ReadDir(target)
	if err != nil {
		return "", err
	}
	var jar, entry string
	for _, item := range jars {
		if !item.Type().IsRegular() || !strings.EqualFold(filepath.Ext(item.Name()), ".jar") {
			continue
		}
		file := filepath.Join(target, item.Name())
		s, e := checkJar(file)
		if e != nil {
			continue
		}
		if jar != "" {
			return "", errors.New("JAR_MULTI 检测到多个启动包")
		}
		jar, entry = file, s
	}
	if jar == "" {
		return "", errors.New("JAR_ENTRY 未找到有效 Spring Boot 可执行 JAR")
	}
	if err := copyOne(ctx, jar, filepath.Join(out, "app.jar")); err != nil {
		return "", err
	}
	for _, name := range p.Scripts {
		if !fs.ValidPath(name) || !strings.EqualFold(path.Ext(name), ".sql") {
			return "", errors.New("SQL_PATH 非法路径")
		}
		if e := copyOne(ctx, filepath.Join(src, "backend", "sql", name), filepath.Join(out, "sql", name)); e != nil {
			return "", e
		}
	}
	return entry, nil
}
func inventory(dir string) ([]Entry, error) { return inventoryContext(context.Background(), dir) }
func inventoryContext(ctx context.Context, dir string) (entries []Entry, err error) {
	err = filepath.WalkDir(dir, func(f string, d fs.DirEntry, e error) error {
		if e != nil || d.IsDir() {
			return e
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("不允许链接或特殊文件 %s", f)
		}
		if d.Name() == ".DS_Store" {
			return nil
		}
		rel, e := filepath.Rel(dir, f)
		if e != nil {
			return e
		}
		a, e := digest(ctx, f, filepath.ToSlash(rel))
		if e == nil {
			entries = append(entries, a)
		}
		return e
	})
	return
}
