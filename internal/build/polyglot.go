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

func buildPythonBundle(ctx context.Context, back, dest string, rep *Report, p detect.Project, o Options, run func(string, []string, string) error) error {
	o.mark(4, "准备 Python 应用与依赖")
	pyExe := jvm.FindPython()
	if pyExe == "" {
		return errors.New("PYTHON 未找到 Python 3 运行环境，请先安装 Python 3 并加入 PATH")
	}
	rep.Maven = version(ctx, pyExe, back)

	appDst := filepath.Join(dest, "python-app")
	if err := copyPolyglotTree(ctx, back, appDst, false); err != nil {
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
	if err := copyPolyglotTree(ctx, back, appDst, true); err != nil {
		return err
	}
	rep.StartClass = a.StartFile
	return checkPolyglotBundle(dest, p)
}

// copyPolyglotTree copies backend files into the bundle without symlinks, VCS metadata,
// or secrets, optionally including production node_modules (resolving only in-tree files).
func copyPolyglotTree(ctx context.Context, src, dst string, includeNodeModules bool) error {
	srcReal, err := filepath.EvalSymlinks(src)
	if err != nil {
		return err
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
			// Inside node_modules (e.g. pnpm/yarn links), only accept regular targets strictly inside src.
			target, err := filepath.EvalSymlinks(f)
			if err != nil {
				return nil
			}
			tRel, err := filepath.Rel(srcReal, target)
			if err != nil || !filepath.IsLocal(tRel) {
				return nil
			}
			st, err := os.Stat(target)
			if err != nil || !st.Mode().IsRegular() {
				return nil
			}
			return copyOne(ctx, target, filepath.Join(dst, rel))
		}
		if !d.Type().IsRegular() {
			return nil
		}
		return copyOne(ctx, f, filepath.Join(dst, rel))
	})
}

// sanitizeBundleTree removes symlinks, caches, and bytecode from pip-installed directories.
func sanitizeBundleTree(root string) error {
	var remove []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() && (d.Name() == "__pycache__" || d.Name() == "bin") {
			remove = append(remove, p)
			return filepath.SkipDir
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
	if a == nil || !detect.ValidPolyglotStartFile(a.StartFile) {
		return errors.New("ENTRY 缺少有效的启动入口配置")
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
