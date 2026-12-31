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
	"runtime"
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
	rep.Python = o.version(ctx, pyExe, back)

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

func modernYarn(dir, version string) bool {
	if version != "" && version != "unknown" {
		return !strings.HasPrefix(version, "1.")
	}
	_, err := os.Stat(filepath.Join(dir, ".yarnrc.yml"))
	return err == nil
}

func buildNodeBundle(ctx context.Context, back, dest string, rep *Report, p detect.Project, o Options, run func(string, []string, string) error) error {
	o.mark(4, "准备 Node.js 后端与依赖")
	nodeExe := jvm.FindNode()
	if nodeExe == "" {
		return errors.New("NODE 未找到 Node.js 运行环境，请先安装 Node.js 并加入 PATH")
	}
	rep.Node = o.version(ctx, nodeExe, back)

	var pkg detect.NodePackage
	raw, err := os.ReadFile(filepath.Join(back, "package.json"))
	if err != nil || json.Unmarshal(raw, &pkg) != nil {
		return errors.New("NODE 无法读取暂存的 package.json，请重新扫描后构建")
	}
	a := p.Adapt
	needInstall := pkg.HasDependencies() || a.NodeBuild != ""
	if !needInstall && a.NodeManager == "pnpm" {
		st, err := os.Lstat(filepath.Join(back, "pnpm-workspace.yaml"))
		needInstall = err == nil && st.Mode().IsRegular()
	}
	if needInstall {
		mgr := a.NodeManager
		if mgr == "" {
			mgr = "npm"
		}
		rep.NPM = o.version(ctx, mgr, back)
		var install []string
		switch mgr {
		case "pnpm", "yarn":
			install = []string{mgr, "install", "--frozen-lockfile"}
			if o.Offline {
				install = append(install, "--offline")
			}
			if mgr == "pnpm" {
				// After delivery there are no symlinks back to pnpm's virtual store.
				install = append(install, "--config.node-linker=hoisted")
			} else if modernYarn(back, rep.NPM) {
				install = []string{mgr, "install", "--immutable"}
			}
		default:
			if _, err := os.Stat(npmLockPath(back)); err == nil {
				install = o.commands("")[0]
			} else {
				install = []string{"npm", "install", "--no-audit", "--no-fund", "--include=dev"}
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
			prune := []string{"npm", "prune", "--omit=dev", "--no-fund", "--no-audit"}
			if o.Offline {
				prune = append(prune, "--offline")
			}
			if o.Official {
				prune = append(prune, "--registry=https://registry.npmjs.org")
			}
			if err := run(back, prune, "NODE"); err != nil {
				return err
			}
		}
	}

	o.mark(5, "检查 Node.js 启动入口并收集发布文件")
	appDst := filepath.Join(dest, "node-app")
	if err := copyNodeTree(ctx, back, appDst, polyglotExcludeFrontend(a)); err != nil {
		return err
	}
	rep.StartClass = a.StartFile
	return checkPolyglotBundle(dest, p)
}

// npm gives shrinkwrap priority when both lockfiles exist.
func npmLockPath(dir string) string {
	p := filepath.Join(dir, "npm-shrinkwrap.json")
	if _, err := os.Lstat(p); !os.IsNotExist(err) {
		return p
	}
	return filepath.Join(dir, "package-lock.json")
}

// Workspace links are resolved only after the whole application has been filtered.
// All files come from the delivered tree, never from the original link target.
type workspaceLink struct{ name, target string }

// Hidden install state records absolute workspace paths and cache locations.
// These files are only consumed by package managers, not the Node runtime.
func nodeInstallState(name string) bool {
	switch strings.ToLower(name) {
	case ".modules.yaml", ".package-lock.json", ".yarn-integrity", ".yarn-state.yml", ".pnpm-workspace-state-v1.json":
		return true
	}
	return false
}

func nodePackageLink(rel string) bool {
	parent := filepath.Dir(rel)
	if strings.HasPrefix(filepath.Base(parent), "@") {
		parent = filepath.Dir(parent)
	}
	return filepath.Base(parent) == "node_modules" && !strings.HasPrefix(filepath.Base(rel), ".")
}

func copyLocalNodePackages(ctx context.Context, back, app string, links []workspaceLink) error {
	if len(links) == 0 {
		return nil
	}
	var lock struct {
		Packages map[string]struct {
			Link     bool
			Resolved string
		}
	}
	if raw, err := os.ReadFile(npmLockPath(back)); err == nil {
		if err = json.Unmarshal(raw, &lock); err != nil {
			return fmt.Errorf("NODE 读取 npm 锁文件失败: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	// Nested workspace dependencies must be complete before their parent is
	// copied. Resolve only the links inside each source, rejecting recursive copies.
	children := make(map[string][]int)
	for idx, link := range links {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !filepath.IsLocal(link.target) || link.target == "." || strings.Contains("/"+filepath.ToSlash(link.target)+"/", "/node_modules/") || !nodePackageLink(link.name) || !filepath.IsLocal(link.name) {
			return fmt.Errorf("NODE 本地依赖 %s 必须位于后端目录内", link.name)
		}
		if item, ok := lock.Packages[filepath.ToSlash(link.name)]; ok && item.Link {
			rel, err := filepath.Localize(strings.TrimPrefix(item.Resolved, "file:"))
			if err != nil || !filepath.IsLocal(rel) || rel != link.target {
				return fmt.Errorf("NODE 本地依赖 %s 与 npm 锁文件不一致", link.name)
			}
		}
		src := filepath.Join(app, link.target)
		if info, e := os.Lstat(filepath.Join(src, "package.json")); e != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("NODE 本地依赖 %s 缺少可交付的 package.json，请检查工作区", link.name)
		}
		for d := filepath.Dir(link.name); d != "."; d = filepath.Dir(d) {
			children[d] = append(children[d], idx)
		}
	}
	visiting, done := map[int]bool{}, map[int]bool{}
	var stage func(int, int) error
	stage = func(idx, depth int) error {
		if done[idx] {
			return nil
		}
		link := links[idx]
		if visiting[idx] || depth > 32 {
			return fmt.Errorf("NODE 本地依赖 %s 存在循环引用或嵌套过深，请调整工作区依赖", link.name)
		}
		visiting[idx] = true
		for _, child := range children[link.target] {
			if err := stage(child, depth+1); err != nil {
				return err
			}
		}
		if err := copyPolyglotTree(ctx, filepath.Join(app, link.target), filepath.Join(app, link.name), true, ""); err != nil {
			return err
		}
		done[idx] = true
		return nil
	}
	for idx := range links {
		if err := stage(idx, 0); err != nil {
			return err
		}
	}
	return nil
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
		if privatePackageConfig(name) || nodeInstallState(name) {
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

func copyNodeTree(ctx context.Context, back, app, excludeRel string) error {
	var links []workspaceLink
	if err := copyTreeWithWorkspaceLinks(ctx, back, app, true, excludeRel, &links); err != nil {
		return err
	}
	return copyLocalNodePackages(ctx, back, app, links)
}

// Without an explicit workspace collection, only links contained in
// node_modules can be materialized by the generic copy operation.
func copyPolyglotTree(ctx context.Context, src, dst string, includeNodeModules bool, excludeRel string) error {
	return copyTreeWithWorkspaceLinks(ctx, src, dst, includeNodeModules, excludeRel, nil)
}
func copyTreeWithWorkspaceLinks(ctx context.Context, src, dst string, includeNodeModules bool, excludeRel string, links *[]workspaceLink) error {
	srcReal, err := filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	nmReal := filepath.Join(srcReal, "node_modules")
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
		inNM := strings.Contains("/"+slash+"/", "/node_modules/")

		if d.IsDir() {
			switch name {
			case ".git", ".idea", ".vscode", ".venv", ".yarn", ".pnpm-store", ".npm", "venv", "__pycache__", ".pytest_cache", ".mypy_cache", ".ruff_cache", ".cache", ".gradle":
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
		if privatePackageConfig(name) || (inNM && nodeInstallState(name)) || (!strings.HasPrefix(slash, "node_modules/") && localDatabaseFile(name)) {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			if !inNM {
				return fmt.Errorf("不复制符号链接 %s", rel)
			}
			target, err := filepath.EvalSymlinks(f)
			if err != nil || !isWithinDir(nmReal, target) {
				if links != nil && nodePackageLink(rel) {
					if err != nil || !isWithinDir(srcReal, target) {
						return fmt.Errorf("NODE 本地依赖 %s 缺失或位于后端目录外", rel)
					}
					local, err := filepath.Rel(srcReal, target)
					if err != nil {
						return err
					}
					*links = append(*links, workspaceLink{rel, local})
				}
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
		metadata := d.Name() == "direct_url.json" && strings.HasSuffix(filepath.Base(filepath.Dir(p)), ".dist-info")
		if metadata || privatePackageConfig(d.Name()) || d.Type()&fs.ModeSymlink != 0 || strings.HasSuffix(d.Name(), ".pyc") || strings.HasSuffix(d.Name(), ".pyo") {
			remove = append(remove, p)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, p := range remove {
		if err := os.RemoveAll(p); err != nil {
			return err
		}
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

	// next start needs the production artifacts, not just an installed CLI.
	// Custom distDir paths can be nested, so inspect them during the same walk.
	checkNext := p.IsNode() && a.Framework == "nextjs" && a.StartFile == "node_modules/next/dist/bin/next"
	hasNextBuild := false
	err = filepath.WalkDir(appDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		rel, err := filepath.Rel(appDir, path)
		if err != nil {
			return err
		}
		dependency := strings.Contains("/"+filepath.ToSlash(rel), "/node_modules/")
		if checkNext && !dependency && d.Name() == "BUILD_ID" && d.Type().IsRegular() {
			dir := filepath.Dir(rel)
			if fi, e := d.Info(); e == nil && fi.Size() > 0 && dir != "." {
				// Custom outputs belong to Next only if they also carry a route manifest.
				routes, e := os.Lstat(filepath.Join(filepath.Dir(path), "routes-manifest.json"))
				if dir == ".next" || (e == nil && routes.Mode().IsRegular()) {
					hasNextBuild = true
				}
			}
		}
		if privatePackageConfig(d.Name()) || (!strings.HasPrefix(filepath.ToSlash(rel), "node_modules/") && localDatabaseFile(d.Name())) {
			return fmt.Errorf("CONFIG 旧构建含本地配置或数据库文件 %s，请重新构建", rel)
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext == ".p12" || ext == ".key" || ext == ".jks" || ext == ".pfx" || ext == ".keystore" {
			return fmt.Errorf("CONFIG 应用包含私钥或密钥库文件 %s，请移出后重建", d.Name())
		}
		return nil
	})
	if err == nil && checkNext && !hasNextBuild {
		return errors.New("NEXT_BUILD 没有找到 Next.js 生产构建。请确认 scripts.build 已运行 next build 并生成 BUILD_ID。")
	}
	return err
}

// Extension modules can be optional or contain several prebuilt variants.
// Record the build host, not an assertion about compatibility with a target.
func (r *Report) noteNativeModules() {
	p := &r.Project
	if !p.IsPython() && !p.IsNode() {
		return
	}
	var first string
	count := 0
	for _, f := range r.Files {
		ext := strings.ToLower(filepath.Ext(f.Path))
		if p.IsNode() {
			if !strings.HasPrefix(f.Path, "node-app/") || ext != ".node" {
				continue
			}
		} else if !(strings.HasPrefix(f.Path, "python-deps/") || strings.HasPrefix(f.Path, "python-app/")) || (ext != ".pyd" && ext != ".so" && ext != ".dylib") {
			continue
		}
		if first == "" {
			first = f.Path
		}
		count++
	}
	if count == 0 {
		return
	}
	tool := r.Python
	if p.IsNode() {
		tool = "Node.js " + r.Node
	}
	msg := fmt.Sprintf("检测到 %d 个原生模块文件。构建环境为 %s/%s，%s。接收电脑的系统、架构或解释器版本不同时，部分模块可能无法加载。请用目标环境重新构建并试运行。", count, runtime.GOOS, runtime.GOARCH, tool)
	p.Findings = append(p.Findings, detect.Finding{Level: "warning", Code: "NATIVE_MODULES", File: first, Message: msg})
}
