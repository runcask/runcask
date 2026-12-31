// Package audit checks deployable resources without retaining matching values.
package audit

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runcask/internal/build"
	"runcask/internal/detect"
	"regexp"
	"strings"
)

type Finding struct {
	File, Rule string
	Line       int
	Block      bool
}
type Report struct {
	labels                     map[string]bool
	Findings                   []Finding
	Scanned, Blocked, Warnings int
}

func (r Report) Check() error {
	for _, f := range r.Findings {
		if f.Block {
			return fmt.Errorf("SENSITIVE %s 第 %d 行 · %s，共 %d 项需处理", f.File, f.Line, f.Rule, r.Blocked)
		}
	}
	return nil
}
func (r *Report) add(f Finding) {
	if f.Block {
		r.Blocked++
	} else {
		r.Warnings++
	}
	if len(r.Findings) < 60 {
		r.Findings = append(r.Findings, f)
	} else if f.Block {
		for i, v := range r.Findings {
			if !v.Block {
				r.Findings[i] = f
				break
			}
		}
	}
}

var assign = regexp.MustCompile(`(?i)(?:^|[\s,;{?&"'])(?:[a-z0-9.-]+[._-])?(?:password|passwd|pwd|secret|client[-_]?secret|api[-_]?key|private[-_]?key|access[-_]?key(?:[-_]?secret)?|access[-_]?token|auth[-_]?token|secret[-_]?key|token|login[-_]?password)["']?[ \t]*[:=][ \t]*("[^"\r\n]*"|'[^'\r\n]*'|[^\s,;#&]+)`)
var messageSlot = regexp.MustCompile(`\{[0-9]+\}`)
var placeholder = regexp.MustCompile(`^\$\{[a-zA-Z0-9_.-]+:?\}$|^\$[A-Z_][A-Z0-9_]*$`)
var credential = regexp.MustCompile(`(?i)(?:https?|postgres(?:ql)?|redis|mysql|mongodb(?:\+srv)?)://[^/\s:@]+:[^@/\s]+@|(?:bearer[ \t]+[A-Za-z0-9._~-]{18,})|(?:AKIA[A-Z0-9]{16}|gh[pousr]_[a-zA-Z0-9]{30,}|sk-[A-Za-z0-9_-]{24,})\b`)
var uiKey = regexp.MustCompile(`(?i)(?:^|[\s,{;"'])(?:password|passwd|pwd|token)["']?\s*:\s*$`)
var uiLabel = regexp.MustCompile(`(?i)^(?:(?:请(?:再次)?输入|请确认)?(?:原|旧|新|当前|登录|确认|重复|用户|支付|原始)?密码[!！。]?|(?:old |new |current |confirm |login )?password|(?:invalid|expired) (?:password|token)|(?:password|token) (?:is )?(?:required|invalid|expired)|please enter (?:your )?(?:old |new |current )?password|X-(?:Access-|Auth-)?Token|Authorization|token)[.!]?$\z`)
var productionAsset = regexp.MustCompile(`(?i)\b(?:active|node_env)["']?\s*[:=]\s*["']?prod(?:uction)?\b`)
var prod = regexp.MustCompile(`(?i)(?:profiles?\.active|spring_profiles_active|quarkus\.profile|micronaut\.environments)["']?\s*[:=]\s*["']?prod(?:uction)?\b`)
var remote = regexp.MustCompile(`(?i)jdbc:(?:mysql|postgresql|mariadb|sqlserver)://([^/:;\s"'?]+)`)
var xmlSecret = regexp.MustCompile(`(?i)<(?:password|passwd|secret|api[-_]?key|access[-_]?token|client[-_]?secret)>\s*([^<\s][^<]*)<`)
var sqlUser = regexp.MustCompile(`(?i)\bidentified\s+(?:with\s+[a-z_]+\s+)?by\s+['"][^'"]+['"]`)
var privateBody = regexp.MustCompile(`[A-Za-z0-9+/]{48,}`)
var private = regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----`)

func (r *Report) text(ctx context.Context, name string, b []byte) error {
	r.Scanned++
	ext := strings.ToLower(filepath.Ext(name))
	frontend := ext == ".js" || ext == ".mjs" || ext == ".ts" || ext == ".vue" || ext == ".jsx" || ext == ".tsx"
	code := frontend || ext == ".java" || ext == ".kt" || ext == ".sql" || ext == ".py" || ext == ".cjs"
	for line := 1; len(b) > 0; line++ {
		if e := ctx.Err(); e != nil {
			return e
		}
		var v []byte
		v, b, _ = bytes.Cut(b, []byte("\n"))
		v = bytes.TrimSpace(v)
		if len(v) == 0 {
			continue
		}
		add := func(rule string, block bool) { r.add(Finding{name, rule, line, block}) }
		// Client libraries also contain bare PEM delimiters used to format keys.
		if private.Match(v) && (!code || privateBody.Match(v) || privateBody.Match(b[:min(len(b), 160)])) {
			add("私钥内容", true)
		}
		if credential.Match(v) {
			add("访问令牌或含口令的连接地址", true)
		}
		if bytes.HasPrefix(v, []byte("#")) || bytes.HasPrefix(v, []byte("//")) || bytes.HasPrefix(v, []byte("--")) {
			continue
		}
		for _, m := range assign.FindAllSubmatch(v, -1) {
			// A message bundle may use dotted keys ending in ".token" for parser diagnostics.
			if strings.HasSuffix(name, "messages.properties") && bytes.Contains(v, []byte(".token=")) && messageSlot.Match(v) {
				add("消息资源中的 token 字段", false)
				break
			}
			val := strings.TrimSpace(string(m[1]))
			quoted := strings.HasPrefix(val, "'") || strings.HasPrefix(val, "\"")
			val = strings.Trim(val, "\"' ")
			if val == "" || val == "null" || placeholder.MatchString(val) || strings.HasPrefix(val, "process.env.") || strings.HasPrefix(val, "import.meta.env.") {
				continue
			}
			if detect.ExampleSetting(val) {
				add("示例环境变量含默认值，发布前请核对弱口令风险", false)
				continue
			}
			key := m[0][:len(m[0])-len(m[1])]
			if (frontend || ext == ".json") && quoted && uiKey.Match(key) && (uiLabel.MatchString(val) || len(r.labels) > 0 && detect.ReviewableLabel(val) && r.labels[detect.LabelHash(val)]) {
				add("界面文案，请确认未用作真实凭据", false)
				continue
			}
			if code && !quoted {
				continue
			}
			add("固定口令或接口密钥", true)
			break
		}
		if ext == ".xml" {
			for _, m := range xmlSecret.FindAllSubmatch(v, -1) {
				if !placeholder.Match(bytes.TrimSpace(m[1])) {
					add("XML 中的固定凭据", true)
					break
				}
			}
		}
		if ext == ".sql" && sqlUser.Match(v) {
			add("SQL 中的固定账号口令", true)
		}
		if prod.Match(v) {
			add("启用生产配置", true)
		} else if productionAsset.Match(v) {
			add("生产模式标记，请确认使用本地配置", !frontend && !bytes.Contains(bytes.ToLower(v), []byte("node_env")) && ext != ".json")
		}
		for _, m := range remote.FindAllSubmatch(v, -1) {
			host := strings.ToLower(string(m[1]))
			if host != "127.0.0.1" && host != "localhost" && !strings.HasPrefix(host, "$") {
				add("外部数据库地址", true)
				break
			}
		}
	}
	return nil
}
func (r *Report) wanted(name string) bool {
	base := strings.ToLower(filepath.Base(name))
	ext := filepath.Ext(base)
	switch ext {
	case ".pfx", ".p12", ".key", ".jks", ".keystore":
		r.add(Finding{name, "私钥或密钥库文件", 1, true})
		return false
	}
	if strings.HasPrefix(base, "application-prod.") || base == ".env.production" {
		r.add(Finding{name, "生产配置文件，请复核用途", 1, false})
	}
	if strings.HasPrefix(base, ".env") || base == ".npmrc" {
		return true
	}
	switch ext {
	case ".jsx", ".tsx", ".env", ".json", ".yaml", ".yml", ".properties", ".xml", ".conf", ".ini", ".pem", ".sql", ".js", ".mjs", ".cjs", ".html", ".ts", ".vue", ".kt", ".java", ".toml", ".py":
		return true
	}
	return false
}
func (r *Report) read(ctx context.Context, name string, src io.Reader, remaining *int64) error {
	const limit = 64 << 20
	b, e := io.ReadAll(io.LimitReader(src, limit+1))
	if e != nil {
		return e
	}
	*remaining -= int64(len(b))
	if len(b) > limit || *remaining < 0 {
		return fmt.Errorf("SENSITIVE 资源超出检查容量，未完成检查 %s", name)
	}
	return r.text(ctx, name, b)
}
func (r *Report) jar(ctx context.Context, path, name string, remaining *int64) error {
	z, e := zip.OpenReader(path)
	if e != nil {
		return fmt.Errorf("JAR 无法检查 %s", name)
	}
	defer z.Close()
	for _, f := range z.File {
		if e = ctx.Err(); e != nil {
			return e
		}
		if f.FileInfo().IsDir() || !r.wanted(name+"!/"+f.Name) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		err = r.read(ctx, name+"!/"+f.Name, rc, remaining)
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// Scan skips dependency and build trees for source previews. Packaging always checks the actual output.
func Scan(ctx context.Context, root string, source bool, labels ...string) (Report, error) {
	var r Report
	if !source {
		labels = nil
		if st, e := os.Lstat(filepath.Join(root, "manifest.json")); e == nil && st.Mode().IsRegular() && st.Size() <= 64<<20 {
			if p, e := build.ProjectAt(root); e == nil && p.Adapt != nil {
				labels = p.Adapt.UILabelHashes
			}
		}
	}
	if len(labels) > 0 && len(labels) <= 32 {
		r.labels = make(map[string]bool)
		for _, hash := range labels {
			r.labels[hash] = true
		}
	}
	remaining := int64(384 << 20)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == root && !d.IsDir() {
			return fmt.Errorf("SENSITIVE 请选择普通目录")
		}
		if d.IsDir() {
			if source && path != root {
				switch d.Name() {
				case ".git", "node_modules", ".idea", ".gradle", ".cache", ".venv", "venv", "__pycache__", ".pytest_cache":
					return filepath.SkipDir
				case "target", "build", "dist", "logs":
					if rel, err := filepath.Rel(root, path); err == nil {
						parent := filepath.ToSlash(filepath.Dir(rel))
						if parent != "src" && !strings.HasPrefix(parent, "src/") && !strings.Contains("/"+parent+"/", "/src/") {
							return filepath.SkipDir
						}
					}
				}
			}
			return nil
		}
		rel, e := filepath.Rel(root, path)
		if e != nil {
			return e
		}
		rel = filepath.ToSlash(rel)
		if !d.Type().IsRegular() {
			if source {
				return nil
			}
			return fmt.Errorf("SENSITIVE 检查对象不是普通文件 %s", rel)
		}
		if !source && rel == "manifest.json" {
			return nil
		}
		// Inside third-party vendored dependency trees in built bundles, still block private key files and .env files
		// without triggering heuristic false positives on upstream library source code.
		if !source && (strings.HasPrefix(rel, "python-deps/") || strings.Contains("/"+rel, "/node_modules/")) {
			base := strings.ToLower(filepath.Base(rel))
			ext := filepath.Ext(base)
			switch ext {
			case ".pfx", ".p12", ".key", ".jks", ".keystore":
				r.add(Finding{rel, "私钥或密钥库文件", 1, true})
			}
			if !strings.HasPrefix(base, ".env") {
				return nil
			}
		}
		lower := strings.ToLower(rel)
		if strings.HasSuffix(lower, ".jar") || strings.HasSuffix(lower, ".war") {
			return r.jar(ctx, path, rel, &remaining)
		}
		if !r.wanted(rel) {
			return nil
		}
		f, e := os.Open(path)
		if e != nil {
			return e
		}
		defer f.Close()
		return r.read(ctx, rel, f, &remaining)
	})
	return r, err
}
