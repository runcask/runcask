// Package build creates private inputs for a later runtime packager.
// A copy protects ordinary builds from writing into the source. It is NOT a sandbox.
package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runcask/internal/detect"
	"runcask/internal/jvm"
	"strings"
	"time"
)

type Options struct {
	Previous, Expected, LogFile string
	Choices                     detect.Choices
	Offline, Official, Central  bool
	Progress                    func(int, string)
}

// Use an isolated Maven settings file only when explicitly requested.
func (o Options) repository(cmd *exec.Cmd, tmp string) error {
	base := strings.ToLower(filepath.Base(cmd.Args[0]))
	if !o.Central || (base != "mvn" && base != "mvn.cmd" && base != "mvn.bat") {
		return nil
	}
	file := filepath.Join(tmp, "central.xml")
	settings := "<settings><mirrors><mirror><id>p2a-central</id><mirrorOf>*</mirrorOf><url>https://repo.maven.apache.org/maven2/</url></mirror></mirrors></settings>"
	if e := os.WriteFile(file, []byte(settings), 0600); e != nil {
		return e
	}
	cmd.Args = append(cmd.Args, "-s", file)
	return nil
}
func (o Options) mark(step int, label string) {
	if o.Progress != nil {
		o.Progress(step, label)
	}
}

type Step struct {
	Command      string
	Milliseconds int64
}
type Report struct {
	WebKey, JavaKey                        string   `json:",omitempty"`
	Reused                                 []string `json:",omitempty"`
	Project                                detect.Project
	Revision                               string
	Worktree                               string
	BuiltUTC, StartClass, Node, NPM, Maven string
	Python                                 string `json:",omitempty"`
	Steps                                  []Step
	Inputs, Files                          []Entry
}

func (o Options) commands(module string) [][]string {
	n := []string{"npm", "ci", "--no-audit", "--no-fund", "--include=dev"}
	m := []string{"mvn", "-B", "-ntp", "-pl", module, "-am", "package"}
	if o.Offline {
		n = append(n, "--offline")
		m = append(m, "-o")
	} else {
		n = append(n, "--prefer-offline")
	}
	if o.Official {
		n = append(n, "--replace-registry-host=registry.npmmirror.com", "--registry=https://registry.npmjs.org")
	}
	return [][]string{n, {"npm", "run", "build:prod"}, m}
}
func (o Options) configureNode(cmd *exec.Cmd, tool string) {
	if tool != "npm" && tool != "pnpm" && tool != "yarn" && tool != "node" {
		return
	}
	if cmd.Env == nil {
		cmd.Env = os.Environ()
	}
	if node := jvm.FindNode(); node != "" {
		cmd.Env = append(cmd.Env, "PATH="+filepath.Dir(node)+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	if o.Offline {
		cmd.Env = append(cmd.Env, "YARN_ENABLE_NETWORK=false", "COREPACK_ENABLE_NETWORK=0", "npm_config_offline=true")
	}
}

func (o Options) version(ctx context.Context, tool, dir string) string {
	cmd := exec.CommandContext(ctx, jvm.ResolveTool(tool), "--version")
	o.configureNode(cmd, tool)
	cmd.Dir = dir
	b, e := cmd.Output()
	if e != nil {
		return "unknown"
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")[0]
}
func revision(ctx context.Context, root string) (string, string) {
	cmd := exec.CommandContext(ctx, "git", "--no-optional-locks", "-C", root, "rev-parse", "HEAD")
	rev, e := cmd.Output()
	if e != nil {
		return "", "unknown"
	}
	status, err := exec.CommandContext(ctx, "git", "--no-optional-locks", "-C", root, "status", "--porcelain", "-uall").Output()
	if err != nil {
		return strings.TrimSpace(string(rev)), "unknown"
	}
	state := "clean"
	if len(status) > 0 {
		state = "modified"
	}
	return strings.TrimSpace(string(rev)), state
}
func outputPath(root, out string) (string, error) {
	if out == "" {
		return "", errors.New("OUT_REQUIRED 请通过 -out 指定新的目录")
	}
	out, e := filepath.Abs(out)
	if e != nil {
		return "", e
	}
	// Fresh portable installs have no local/ directory. Check the nearest
	// existing ancestor before creating anything, including through aliases.
	ancestor := filepath.Dir(out)
	for {
		_, err := os.Lstat(ancestor)
		if err == nil {
			break
		}
		if !os.IsNotExist(err) || filepath.Dir(ancestor) == ancestor {
			return "", fmt.Errorf("OUT_PARENT 无法访问输出父目录: %w", err)
		}
		ancestor = filepath.Dir(ancestor)
	}
	parent, e := filepath.EvalSymlinks(ancestor)
	if e != nil {
		return "", fmt.Errorf("OUT_PARENT 无法解析输出父目录: %w", e)
	}
	if st, err := os.Stat(parent); err != nil || !st.IsDir() {
		return "", errors.New("OUT_PARENT 输出父路径必须是目录")
	}
	suffix, e := filepath.Rel(ancestor, out)
	if e != nil || !filepath.IsLocal(suffix) {
		return "", errors.New("OUT_PARENT 输出路径无效")
	}
	out = filepath.Join(parent, suffix)
	abs, e := filepath.Abs(root)
	if e != nil {
		return "", e
	}
	real, e := filepath.EvalSymlinks(abs)
	if e != nil {
		return "", e
	}
	rel, e := filepath.Rel(real, out)
	if e == nil && filepath.IsLocal(rel) {
		return "", errors.New("OUT_INSIDE 输出目录不能在原项目内")
	}
	// Resolve existing parents by identity as well, including case-insensitive volumes.
	info, e := os.Stat(real)
	if e != nil {
		return "", e
	}
	for d := parent; ; d = filepath.Dir(d) {
		if x, err := os.Stat(d); err == nil && os.SameFile(x, info) {
			return "", errors.New("OUT_INSIDE 输出目录不能在原项目内")
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	if _, e = os.Lstat(out); !os.IsNotExist(e) {
		return "", errors.New("OUT_EXISTS 已有路径受保护，请换用新目录")
	}
	return out, nil
}
func Run(ctx context.Context, root, out string, o Options) (Report, error) {
	var rep Report
	if err := ctx.Err(); err != nil {
		return rep, err
	}
	o.mark(1, "复制源码并清理开发配置")
	dst, e := outputPath(root, out)
	if e != nil {
		return rep, e
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return rep, fmt.Errorf("OUT_PARENT 创建输出父目录失败: %w", err)
	}
	tmp, e := os.MkdirTemp(filepath.Dir(dst), ".runcask-")
	if e != nil {
		return rep, e
	}
	defer os.RemoveAll(tmp)
	if p := detect.Inspect(root, o.Choices); p.Adapt != nil {
		rep, e = adaptBuild(ctx, root, tmp, p, o)
		if e != nil {
			return rep, e
		}
		if e = buildServices(ctx, root, tmp, &rep, o); e != nil {
			return rep, e
		}
		return finish(ctx, rep, filepath.Join(tmp, "bundle"), dst)
	}
	src := filepath.Join(tmp, "source")
	if e = stageContext(ctx, root, src); e != nil {
		return rep, fmt.Errorf("COPY %w", e)
	}
	p := detect.Scan(src)
	if !p.Ready() {
		return rep, errors.New("SCAN 副本未通过检查")
	}
	rep.Project = p
	original := detect.Scan(root)
	if !original.Ready() {
		return rep, errors.New("SCAN 源项目发生变动")
	}
	rep.Project.Findings = original.Findings
	rep.Revision, rep.Worktree = revision(ctx, root)
	rep.Inputs, e = inventoryContext(ctx, src)
	if e != nil {
		return rep, e
	}
	if e = cleanResources(filepath.Join(src, "backend", p.Module, "src", "main", "resources")); e != nil {
		return rep, e
	}
	if e = cleanLogin(filepath.Join(src, "frontend")); e != nil {
		return rep, e
	}
	hit := o.plan(ctx, &rep)
	if hit.Web {
		if e = o.reuse(ctx, &rep, true, filepath.Join(src, "frontend", "dist")); e != nil {
			return rep, e
		}
	} else {
		rep.Node = o.version(ctx, "node", tmp)
		rep.NPM = o.version(ctx, "npm", tmp)
	}
	if !hit.Java {
		rep.Maven = o.version(ctx, "mvn", tmp)
	}
	for i, args := range o.commands(p.Module) {
		if i < 2 && hit.Web {
			continue
		}
		if i == 2 && hit.Java {
			if e = o.reuse(ctx, &rep, false, filepath.Join(src, "backend", p.Module, "target", "reused.jar")); e != nil {
				return rep, e
			}
			continue
		}
		sub := "frontend"
		if i == 2 {
			sub = "backend"
		}
		o.mark(i+2, []string{"安装前端依赖", "编译 Vue 页面", "编译 Spring Boot 后端"}[i])
		step := Step{Command: strings.Join(args, " ")}
		fmt.Fprintf(os.Stderr, "[%d/3] %s\n", i+1, step.Command)
		cmd := exec.CommandContext(ctx, jvm.ResolveTool(args[0]), args[1:]...)
		cmd.Dir = filepath.Join(src, sub)
		if e = o.repository(cmd, tmp); e != nil {
			return rep, e
		}
		cmd.Env = append(os.Environ(), "npm_config_logs_dir="+filepath.Join(tmp, "npm-logs"), "npm_config_update_notifier=false")
		o.configureNode(cmd, args[0])
		start := time.Now()
		// Do not persist raw tool output in reports or API. Optionally tee to a private local file.
		if e = runCommandLog(ctx, cmd, []string{"NPM_CI", "VITE", "MAVEN"}[i], o.LogFile); e != nil {
			return rep, e
		}
		step.Milliseconds = time.Since(start).Milliseconds()
		rep.Steps = append(rep.Steps, step)
	}
	o.mark(5, "收集前后端和 SQL，生成校验清单")
	bundle := filepath.Join(tmp, "bundle")
	rep.StartClass, e = assemble(ctx, src, bundle, p)
	if e != nil {
		return rep, e
	}
	return finish(ctx, rep, bundle, dst)
}
func finish(ctx context.Context, rep Report, bundle, dst string) (Report, error) {
	var e error
	rep.Files, e = inventoryContext(ctx, bundle)
	if e != nil {
		return rep, e
	}
	rep.noteNativeModules()
	rep.BuiltUTC = time.Now().UTC().Format(time.RFC3339)
	b, e := json.MarshalIndent(rep, "", "  ")
	if e != nil {
		return rep, e
	}
	if e = os.WriteFile(filepath.Join(bundle, "manifest.json"), b, 0600); e != nil {
		return rep, e
	}
	if e = VerifyContext(ctx, bundle); e != nil {
		return rep, e
	}
	if ctx.Err() != nil {
		return rep, ctx.Err()
	}
	if _, e = os.Lstat(dst); !os.IsNotExist(e) {
		return rep, errors.New("OUT_EXISTS 输出路径已存在")
	}
	return rep, os.Rename(bundle, dst)
}
func Verify(dir string) error { return VerifyContext(context.Background(), dir) }

// ParseManifest validates the schema shared by build directories and portable app archives.
func ParseManifest(b []byte) (Report, error) {
	var r Report
	if json.Unmarshal(b, &r) != nil || r.Project.Version != detect.Version || len(r.Files) < 1 || (r.Project.Adapt == nil && len(r.Files) < 3) {
		return Report{}, errors.New("MANIFEST 构建清单无效")
	}
	return r, nil
}

func VerifyContext(ctx context.Context, dir string) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	mf := filepath.Join(dir, "manifest.json")
	if st, e := os.Lstat(mf); e != nil || !st.Mode().IsRegular() || st.Size() > 64<<20 {
		return errors.New("MANIFEST 缺少常规清单文件或清单过大")
	}
	b, e := os.ReadFile(mf)
	if e != nil {
		return e
	}
	r, e := ParseManifest(b)
	if e != nil {
		return e
	}
	got, e := inventoryContext(ctx, dir)
	if e != nil {
		return e
	}
	idx := 0
	for _, a := range got {
		if a.Path == "manifest.json" {
			continue
		}
		if idx >= len(r.Files) || a != r.Files[idx] {
			return fmt.Errorf("HASH 文件不符 %s", a.Path)
		}
		idx++
	}
	if idx != len(r.Files) {
		return errors.New("HASH 缺少文件")
	}
	return nil
}
