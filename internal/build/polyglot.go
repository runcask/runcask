package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runcask/internal/detect"
	"runcask/internal/jvm"
	"strings"
)

func hasPythonRequirements(reqPath string) bool {
	b, err := os.ReadFile(reqPath)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		return true
	}
	return false
}

func polyglotExcludeFrontend(a *detect.Plan) string {
	if a == nil || a.Frontend == "" || (a.Backend != "" && a.Backend != ".") {
		return ""
	}
	rel := filepath.ToSlash(filepath.Clean(a.Frontend))
	if rel == "." || strings.HasPrefix(rel, "..") {
		return ""
	}
	return rel
}

func buildPythonBundle(ctx context.Context, back, dest string, rep *Report, p detect.Project, o Options, run func(string, []string, string) error) error {
	o.mark(4, "准备 Python 应用与依赖")
	pyExe := jvm.FindPython()
	if pyExe == "" {
		return errors.New("PYTHON 未找到 Python 3 运行环境，请先安装 Python 3 并加入 PATH")
	}
	rep.Maven = version(ctx, pyExe, back)

	appDst := filepath.Join(dest, "python-app")
	if err := copyPolyglotTree(ctx, back, appDst, false, polyglotExcludeFrontend(p.Adapt)); err != nil {
		return err
	}

	reqFile := filepath.Join(back, "requirements.txt")
	if hasPythonRequirements(reqFile) {
		depsDst := filepath.Join(dest, "python-deps")
		if err := os.MkdirAll(depsDst, 0700); err != nil {
			return err
		}
		args := []string{pyExe, "-m", "pip", "install", "--no-compile", "--target", depsDst, "-r", reqFile}
		if o.Offline {
			args = append(args, "--no-index")
		}
		if err := run(back, args, "PYTHON"); err != nil {
			return err
		}
		if err := sanitizeBundleTree(depsDst); err != nil {
			return err
		}
	}

	o.mark(5, "检查 Python 启动入口并收集发布文件")
	rep.StartClass = p.Adapt.StartFile
	return checkPolyglotBundle(dest, p)
}

func buildNodeBundle(ctx context.Context, back, dest string, rep *Report, p detect.Project, o Options, run func(string, []string, string) error) error {
	o.mark(4, "准备 Node.js 后端与依赖")
	nodeExe := jvm.FindNode()
	if nodeExe == "" {
		return errors.New("NODE 未找到 Node.js 运行环境，请先安装 Node.js 并加入 PATH")
	}
	rep.Node = version(ctx, nodeExe, back)

	var pkg struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if raw, err := os.ReadFile(filepath.Join(back, "package.json")); err == nil {
		_ = json.Unmarshal(raw, &pkg)
	}
	a := p.Adapt
	needInstall := len(pkg.Dependencies) > 0 || len(pkg.DevDependencies) > 0 || a.NodeBuild != ""
	if needInstall {
		mgr := a.NodeManager
		if mgr == "" {
			mgr = "npm"
		}
		rep.NPM = version(ctx, mgr, back)
		var install []string
		switch mgr {
		case "pnpm", "yarn":
			install = []string{mgr, "install", "--frozen-lockfile"}
			if o.Offline {
				install = append(install, "--offline")
			}
			if mgr == "yarn" {
				if _, err := os.Stat(filepath.Join(back, ".yarnrc.yml")); err == nil {
					install = []string{mgr, "install", "--immutable"}
				}
			}
		default:
			if _, err := os.Stat(filepath.Join(back, "package-lock.json")); err == nil {
				install = o.commands("")[0]
			} else {
				install = []string{"npm", "install", "--no-audit", "--no-fund"}
				if o.Offline {
					install = append(install, "--offline")
				} else {
					install = append(install, "--prefer-offline")
				}
				if o.Official {
					install = append(install, "--registry=https://registry.npmjs.org")
				}
			}
		}
		if err := run(back, install, "NODE"); err != nil {
			return err
		}
		if a.NodeBuild != "" {
			if err := run(back, []string{mgr, "run", a.NodeBuild}, "NODE"); err != nil {
				return err
			}
		}
		if mgr == "npm" && len(pkg.DevDependencies) > 0 && p.Engine() != "nextjs" {
			_ = run(back, []string{"npm", "prune", "--omit=dev"}, "NODE")
		}
	}

	o.mark(5, "检查 Node.js 启动入口并收集发布文件")
	appDst := filepath.Join(dest, "node-app")
	if err := copyPolyglotTree(ctx, back, appDst, true, polyglotExcludeFrontend(a)); err != nil {
		return err
	}
	rep.StartClass = a.StartFile
	return checkPolyglotBundle(dest, p)
}

func isWithinDir(baseReal, targetReal string) bool {
	rel, err := filepath.Rel(baseReal, targetReal)
	return err == nil && filepath.IsLocal(rel)
}

func copyFileIfAbsent(ctx context.Context, src, dst string) error {
	if _, err := os.Lstat(dst); err == nil {
		return nil
	}
	return copyOne(ctx, src, dst)
}

// copyResolvedNodeDir materializes a symlinked package directory inside node_modules
// (such as pnpm's node_modules/<pkg> -> .pnpm/...) into regular files with cycle and
// confinement protection so the final bundle contains zero symlinks.
func copyResolvedNodeDir(ctx context.Context, srcDir, dstDir, nmReal string, visited map[string]bool, depth int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if depth > 24 {
		return nil
	}
	realDir, err := filepath.EvalSymlinks(srcDir)
	if err != nil || !isWithinDir(nmReal, realDir) || visited[realDir] {
		return nil
	}
	visited[realDir] = true
	defer delete(visited, realDir)

	if err := os.MkdirAll(dstDir, 0700); err != nil {
		return err
	}
	entries, err := os.ReadDir(realDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		if name == ".bin" || name == ".git" || name == ".DS_Store" || strings.HasPrefix(name, "._") {
			continue
		}
		if strings.HasPrefix(name, ".env") && name != ".env.example" && name != ".env.sample" {
			continue
		}
		from := filepath.Join(realDir, name)
		to := filepath.Join(dstDir, name)
		if entry.Type()&fs.ModeSymlink != 0 {
			target, err := filepath.EvalSymlinks(from)
			if err != nil || !isWithinDir(nmReal, target) {
				continue
			}
			st, err := os.Stat(target)
			if err != nil {
				continue
			}
			if st.IsDir() {
				if err := copyResolvedNodeDir(ctx, target, to, nmReal, visited, depth+1); err != nil {
					return err
				}
			} else if st.Mode().IsRegular() {
				if err := copyFileIfAbsent(ctx, target, to); err != nil {
					return err
				}
			}
			continue
		}
		if entry.IsDir() {
			if err := copyResolvedNodeDir(ctx, from, to, nmReal, visited, depth+1); err != nil {
				return err
			}
			continue
		}
		if entry.Type().IsRegular() {
			if err := copyFileIfAbsent(ctx, from, to); err != nil {
				return err
			}
		}
	}
	return nil
}

// copyPolyglotTree copies backend files into the bundle without symlinks, VCS metadata,
// or secrets, optionally including production node_modules (materializing pnpm/yarn
// directory and file symlinks strictly confined within node_modules).
func copyPolyglotTree(ctx context.Context, src, dst string, includeNodeModules bool, excludeRel string) error {
	srcReal, err := filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	nmReal := filepath.Join(srcReal, "node_modules")
	if evalNM, err := filepath.EvalSymlinks(nmReal); err == nil {
		nmReal = evalNM
	}
	return filepath.WalkDir(src, func(f string, d fs.DirEntry, walkErr error) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, f)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0700)
		}
		name := d.Name()
		slash := filepath.ToSlash(rel)
		if excludeRel != "" && (slash == excludeRel || strings.HasPrefix(slash, excludeRel+"/")) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		inNM := slash == "node_modules" || strings.HasPrefix(slash, "node_modules/")

		if d.IsDir() {
			switch name {
			case ".git", ".idea", ".vscode", ".venv", "venv", "__pycache__", ".pytest_cache", ".mypy_cache", ".ruff_cache", ".cache", ".gradle":
				return filepath.SkipDir
			case "node_modules":
				if !includeNodeModules {
					return filepath.SkipDir
				}
			case ".bin":
				if inNM {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if name == ".DS_Store" || strings.HasPrefix(name, "._") || strings.HasSuffix(name, ".pyc") || strings.HasSuffix(name, ".pyo") {
			return nil
		}
		if strings.HasPrefix(name, ".env") && name != ".env.example" && name != ".env.sample" {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			if !inNM {
				return fmt.Errorf("不复制符号链接 %s", rel)
			}
			// Inside node_modules (e.g. pnpm/yarn links), only accept targets strictly inside node_modules.
			target, err := filepath.EvalSymlinks(f)
			if err != nil || !isWithinDir(nmReal, target) {
				return nil
			}
			st, err := os.Stat(target)
			if err != nil {
				return nil
			}
			if st.IsDir() {
				return copyResolvedNodeDir(ctx, target, filepath.Join(dst, rel), nmReal, map[string]bool{}, 0)
			}
			if !st.Mode().IsRegular() {
				return nil
			}
			return copyFileIfAbsent(ctx, target, filepath.Join(dst, rel))
		}
		if !d.Type().IsRegular() {
			return nil
		}
		return copyFileIfAbsent(ctx, f, filepath.Join(dst, rel))
	})
}

// sanitizeBundleTree removes symlinks, caches, bytecode, and top-level pip script folders
// (bin / Scripts) without touching nested Python package modules named bin.
func sanitizeBundleTree(root string) error {
	var remove []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == "__pycache__" {
				remove = append(remove, p)
				return filepath.SkipDir
			}
			if filepath.Dir(p) == root && (d.Name() == "bin" || strings.EqualFold(d.Name(), "Scripts")) {
				remove = append(remove, p)
				return filepath.SkipDir
			}
		}
		if d.Type()&fs.ModeSymlink != 0 || strings.HasSuffix(d.Name(), ".pyc") || strings.HasSuffix(d.Name(), ".pyo") {
			remove = append(remove, p)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, p := range remove {
		_ = os.RemoveAll(p)
	}
	return nil
}

func checkPolyglotBundle(bundle string, p detect.Project) error {
	a := p.Adapt
	if a == nil {
		return errors.New("ENTRY 缺少有效的启动入口配置")
	}
	if err := detect.ValidatePolyglotStart(a.Tool, a.Framework, a.StartFile, a.StartArgs); err != nil {
		return err
	}
	sub := "python-app"
	if p.IsNode() {
		sub = "node-app"
	}
	appDir := filepath.Join(bundle, sub)
	st, err := os.Stat(appDir)
	if err != nil || !st.IsDir() {
		return fmt.Errorf("BUNDLE 缺少 %s 目录", sub)
	}

	// Verify entry file exists inside the bundle.
	entryRel := a.StartFile
	if p.IsPython() && strings.Contains(entryRel, ":") {
		mod, _, _ := strings.Cut(entryRel, ":")
		candFile := strings.ReplaceAll(mod, ".", string(os.PathSeparator)) + ".py"
		candPkg := filepath.Join(strings.ReplaceAll(mod, ".", string(os.PathSeparator)), "__init__.py")
		if _, err := os.Stat(filepath.Join(appDir, candFile)); err != nil {
			if _, err2 := os.Stat(filepath.Join(appDir, candPkg)); err2 != nil {
				return fmt.Errorf("PYTHON_ENTRY 找不到启动模块 %s", a.StartFile)
			}
		}
	} else {
		loc, err := filepath.Localize(entryRel)
		if err != nil || !filepath.IsLocal(loc) {
			return errors.New("ENTRY 启动入口路径非法")
		}
		if fi, err := os.Stat(filepath.Join(appDir, loc)); err != nil || !fi.Mode().IsRegular() {
			return fmt.Errorf("ENTRY 找不到启动入口文件 %s", entryRel)
		}
	}

	// Reject private keys or keystores anywhere inside the packaged app tree.
	return filepath.WalkDir(appDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext == ".p12" || ext == ".key" || ext == ".jks" || ext == ".pfx" || ext == ".keystore" {
			return fmt.Errorf("CONFIG 应用包含私钥或密钥库文件 %s，请移出后重建", d.Name())
		}
		return nil
	})
}
