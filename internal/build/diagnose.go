package build

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runcask/internal/disk"
	"strings"
	"sync"
)

type Diagnosis struct{ Stage, Code, Cause, Fix string }

func (d *Diagnosis) Error() string {
	return fmt.Sprintf("%s [%s] %s。%s", d.Stage, d.Code, d.Cause, d.Fix)
}

type rule struct{ words, code, why, fix string }

var rules = []rule{
	{"no space left|enospc", "DISK", "剩余磁盘空间不足", "清理可用空间后重试，保留数据目录和备份。"},
	{"permission denied|eacces|access is denied", "ACCESS", "构建工具无法读写文件", "检查工程、依赖缓存及输出目录的读写权限。"},
	{"unsupported class file major|unsupportedclassversionerror|invalid target release|release version .* not supported|requires java|invalid source release|release version is not supported|has been compiled by a more recent", "JDK", "编译工具或依赖与 Java 版本不匹配", "核对 Java 版本与 Gradle 或 Maven 插件要求，再到项目设置调整运行库。"},
	{"terminated the handshake|sslhandshakeexception|pkix path|unable to verify the first certificate|certificate has expired|self signed certificate", "TLS", "依赖仓库 TLS 连接失败", "核对系统时间、仓库地址和受信任证书。公开 Maven 项目可尝试切换至 Maven Central。"},
	{"401 unauthorized|status code: 401|status code: 403|e401|e403|return code is: 401", "AUTH", "仓库拒绝访问", "检查本机 Maven、Gradle 或 npm 的私有仓库权限。"},
	{"offline mode|enotcached|cache mode is 'only-if-cached'|no cached version|not available for offline", "CACHE", "离线缓存中缺少依赖", "勾选项目设置中的允许下载缺失依赖，保存后重新构建。"},
	{"econnreset|etimedout|unknownhostexception|unknown host|enotfound|connect timed out|connection refused|name or service not known", "NETWORK", "无法连接依赖仓库", "检查网络、代理和镜像地址后重试。"},
	{"could not find a version that satisfies the requirement|no matching distribution found|requires a different python|is not a supported wheel", "PYTHON_DEP", "找不到与当前 Python 匹配的依赖", "核对 Python 版本、系统架构和 requirements.txt。离线安装请用 PIP_FIND_LINKS 指向匹配的 wheel 目录。"},
	{"no module named pip|no module named 'pip'", "PIP", "当前 Python 缺少 pip", "请使用带 pip 的 Python 3，或用 RUNCASK_PYTHON 指定该解释器。"},
	{"npm ci can only install|in sync|existing package-lock|missing: .* from lock file|err_pnpm_outdated_lockfile|frozen-lockfile|yn0028", "LOCK", "依赖清单与锁文件不一致", "用项目所选的包管理器核对 package.json 和锁文件，更新后再构建。"},
	{"eresolve|unable to resolve dependency tree|peer dependency conflict", "PEER", "Node.js 依赖版本冲突", "检查 package.json 中相关插件与框架的版本范围。"},
	{"heap out of memory|outofmemoryerror|java heap space", "MEMORY", "构建进程内存不足", "关闭占用内存的应用，检查 JVM 或 Node 的内存限制。"},
	{"could not find task|task .* not found|unknown lifecycle phase|missing script:", "TASK", "项目缺少所选构建任务", "核对启动模块和框架选择，确认已配置相应打包插件。"},
	{"compilation failure|cannot find symbol|compilation error|error ts|failed to compile|syntaxerror|error: package", "COMPILE", "源码编译出错", "检查当前模块的源码、导入和依赖，在开发环境查看对应编译器报错。"},
	{"could not resolve|could not find artifact|non-resolvable parent|could not transfer artifact|could not download|e404", "DEPENDENCY", "无法解析项目依赖", "检查依赖坐标、父工程、镜像和仓库设置。"},
}

var scriptLaunchRules = []rule{
	{"address already in use|eaddrinuse|only one usage of each socket address", "PORT", "服务端口已被占用", "检查应用是否读取 PORT，并监听工作台分配的本机地址和端口。"},
	{"node_module_version|err_dlopen_failed|dll load failed|incompatible architecture|not a valid win32 application|invalid elf header|wrong architecture", "NATIVE", "原生依赖与运行环境不匹配或缺少动态库", "核对目标系统、处理器架构及解释器版本，在匹配的环境中安装依赖并重新构建。"},
	{"modulenotfounderror|no module named|err_module_not_found|cannot find module|cannot find package|could not import module", "MODULE", "找不到启动模块或运行依赖", "检查入口路径。Python 请核对 requirements.txt，Node.js 请把运行依赖放入 dependencies，然后重新构建。"},
	{"syntaxerror:|err_require_esm|err_unknown_file_extension", "SYNTAX", "解释器无法加载入口或依赖", "检查解释器版本、模块格式和构建脚本，确认入口指向编译后的可执行代码。"},
	{"no such table:|table .* doesn't exist|relation .* does not exist|unknown column", "SCHEMA", "应用需要的数据表或字段不存在", "先备份数据，再核对数据库类型和初始化、升级脚本的顺序。"},
}

var launchRules = []rule{
	{"unsupportedclassversionerror|compiled by a more recent version", "JDK", "Java 版本低于应用或依赖的要求", "在项目设置中选择更高版本，重新构建并导出。"},
	{"address already in use|port .* already in use|bindexception", "PORT", "服务端口已被占用", "重试会重新分配本机端口。持续失败时请排查代码中固定的端口。"},
	{"noclassdeffounderror|classnotfoundexception|could not find or load main class", "CLASSPATH", "启动类或运行依赖缺失", "使用带运行依赖的独立 JAR。Quarkus 请选择 uber-jar，Micronaut 请检查打包插件。"},
	{"nosuchbeanexception|nosuchbeandefinitionexception|unsatisfieddependencyexception", "BEAN", "框架缺少必需的组件", "检查运行依赖、注解处理器、配置环境及组件注册。"},
	{"redisconnectionfailureexception|redisconnectionexception|unable to connect to redis|noauth authentication", "REDIS", "缓存连接或认证失败", "检查缓存开关及 Redis 连接配置，移除写死的连接信息。"},
	{"communications link failure|access denied for user|unknown database|unable to acquire jdbc|failed to configure a datasource|no suitable driver|sqlnontransientconnectionexception", "DATABASE", "数据库连接或数据源初始化失败", "核对 MySQL 驱动和库名，先在数据库设置中临时试导入。"},
	{"sqlsyntaxerrorexception|table .* doesn't exist|unknown column", "SCHEMA", "应用依赖的表或字段与当前数据库不一致", "检查建表及升级脚本的顺序。请先备份原数据。"},
	{"outofmemoryerror|could not reserve enough space", "MEMORY", "Java 可用内存不足", "关闭占用内存的应用后再试。"},
	{"could not resolve placeholder|configurationexception|configvalidationexception", "CONFIG", "缺少应用运行配置", "检查项目要求的配置项和启用的环境。请勿在安装包中写入真实凭据。"},
}

const (
	diagHeadLimit = 128 << 10
	diagTailLimit = 384 << 10
	diagLogLimit  = diagHeadLimit + diagTailLimit
	diagLineCap   = 64 << 10
)

const (
	diagSecretWord = `(?:password|passwd|passphrase|secret|api[-_]?key|private[-_]?key|access[-_]?key(?:[-_]?secret)?|secret[-_]?key|signing[-_]?key|client[-_]?secret|access[-_]?token|refresh[-_]?token|id[-_]?token|auth[-_]?token|bearer[-_]?token|token|storepass|keypass|trustpass|proxypass|mysql_pwd|pgpassword|dbpwd|userpwd|proxypwd|redispwd|mysqlpwd|pgpwd|adminpwd|rootpwd|loginpwd|authpwd)`
	diagQuotedDbl  = `"(?:\\.|[^"\\\r\n])*"`
	diagQuotedSgl  = `'(?:\\.|[^'\\\r\n])*'`
	diagFlagBare   = `[^\s"'` + "`" + `]+(?:["'` + "`" + `][^\s"'` + "`" + `]+)*`
)

var (
	diagURLSecret     = regexp.MustCompile(`(?i)((?:https?|jdbc:[a-z0-9+:.-]+|postgres(?:ql)?|mysql|mariadb|redis(?:s)?|mongodb(?:\+srv)?|amqps?|socks5h?|s?ftp)://[^/\s:@"'` + "`" + `]*:)([^@/\s"'` + "`" + `]+)(@)`)
	diagBearer        = regexp.MustCompile(`(?i)\b(bearer|basic)([ \t]+)[A-Za-z0-9._~+/=-]{8,}`)
	diagAuthToken     = regexp.MustCompile(`(?i)(authorization[ \t]*:[ \t]*token[ \t]+)[A-Za-z0-9._~+/=-]{6,}`)
	diagTokenPrefix   = regexp.MustCompile(`\b(?:AKIA[A-Z0-9]{16}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|sk-[A-Za-z0-9_-]{20,})\b`)
	diagSpringJSON    = regexp.MustCompile(`(?i)(SPRING_APPLICATION_JSON\s*=\s*)[^\r\n]+`)
	diagQuotedFlagDbl = regexp.MustCompile(`(?i)((?:^|[\s,;(\[` + "`" + `])"(?:-[DP]|--?)(?:[a-z0-9_.-]*?` + diagSecretWord + `|(?:[a-z0-9_.-]*[._-])?pwd)=)((?:\\.|[^"\\\r\n])+)(")`)
	diagQuotedFlagSgl = regexp.MustCompile(`(?i)((?:^|[\s,;(\[` + "`" + `])'(?:-[DP]|--?)(?:[a-z0-9_.-]*?` + diagSecretWord + `|(?:[a-z0-9_.-]*[._-])?pwd)=)((?:\\.|[^'\\\r\n])+)(')`)
	diagFlagEqSecret  = regexp.MustCompile(`(?i)((?:^|[\s,;{(&"'(\[` + "`" + `])(?:-[DP]|--?)(?:[a-z0-9_.-]*?` + diagSecretWord + `|(?:[a-z0-9_.-]*[._-])?pwd)=)(\[REDACTED\]|\$\{[a-zA-Z0-9_.-]+:?\}|` + diagQuotedDbl + `|` + diagQuotedSgl + `|` + diagFlagBare + `)`)
	diagCLISpace      = regexp.MustCompile(`(?i)((?:^|[\s,;(\[` + "`" + `])--?(?:[a-z0-9_.-]*?` + diagSecretWord + `|(?:[a-z0-9_.-]*[._-])?pwd)[ \t]+)(\[REDACTED\]|\$\{[a-zA-Z0-9_.-]+:?\}|` + diagQuotedDbl + `|` + diagQuotedSgl + `|[^\s-"'` + "`" + `][^\s"'` + "`" + `]*(?:["'` + "`" + `][^\s"'` + "`" + `]+)*)`)
	diagQuerySecret   = regexp.MustCompile(`(?i)([?&](?:[a-z0-9_.-]*?` + diagSecretWord + `|(?:[a-z0-9_.-]+[._-])?pwd)=)(\[REDACTED\]|\$\{[a-zA-Z0-9_.-]+:?\}|[^\s&#"'<>` + "`" + `]+)`)
	diagKVSecret      = regexp.MustCompile(`(?i)((?:^|[\s,;{(\["'` + "`" + `])(?:[a-z0-9_.-]*?` + diagSecretWord + `|(?:[a-z0-9_.-]+[._-])?pwd)["']?[ \t]*[:=][ \t]*)(\[REDACTED\]|\$\{[a-zA-Z0-9_.-]+:?\}|` + diagQuotedDbl + `|` + diagQuotedSgl + `|[^\s"'` + "`" + `)}\]]+(?:[)}\]][^\s"'` + "`" + `)}\]]+)*)`)
	diagXMLSecret     = regexp.MustCompile(`(?i)(<(?:[a-z0-9_.-]*?` + diagSecretWord + `)>)([^<\r\n]+)(</)`)
	diagPlaceholder   = regexp.MustCompile(`^\$\{[a-zA-Z0-9_.-]+:?\}$|^\$[A-Z_][A-Z0-9_]*$`)
	diagPEMBegin      = regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----`)
	diagPEMEnd        = regexp.MustCompile(`-----END (?:[A-Z0-9]+ )*PRIVATE KEY-----`)
)

// ResetDiagnosticLog removes a previous local diagnostic log file if it is a regular file.
func ResetDiagnosticLog(path string) {
	if path == "" {
		return
	}
	if st, err := os.Lstat(path); err == nil && st.Mode().IsRegular() {
		_ = os.Remove(path)
	}
}

type diagSink struct {
	path         string
	stage        string
	head         []byte
	tail         []byte
	tailPos      int
	tailFull     bool
	omitted      int64
	pending      []byte
	inPrivateKey bool
	closed       bool
}

func openDiagSink(path, stage string) *diagSink {
	if path == "" {
		return nil
	}
	if st, err := os.Lstat(path); err == nil {
		if !st.Mode().IsRegular() {
			return nil
		}
	} else if !os.IsNotExist(err) {
		return nil
	}
	s := &diagSink{path: path, stage: stage}
	if stage != "" {
		s.appendBounded([]byte("\n=== " + stage + " ===\n"))
	}
	return s
}

func redactMatch(re *regexp.Regexp, line []byte, hasSuffix, skipDashAfterSpace bool) []byte {
	want := 3
	if hasSuffix {
		want = 4
	}
	return re.ReplaceAllFunc(line, func(match []byte) []byte {
		parts := re.FindSubmatch(match)
		if len(parts) != want {
			return match
		}
		rawVal := strings.TrimSpace(string(parts[2]))
		val := strings.Trim(rawVal, `"' `)
		if val == "" || val == "null" || val == "[REDACTED]" || diagPlaceholder.MatchString(val) {
			return match
		}
		if skipDashAfterSpace && len(parts[1]) > 0 && (parts[1][len(parts[1])-1] == ' ' || parts[1][len(parts[1])-1] == '\t') && strings.HasPrefix(rawVal, "-") {
			return match
		}
		out := make([]byte, 0, len(parts[1])+len("[REDACTED]")+8)
		out = append(out, parts[1]...)
		out = append(out, "[REDACTED]"...)
		if hasSuffix {
			out = append(out, parts[3]...)
		}
		return out
	})
}

func (s *diagSink) redactLine(line []byte) []byte {
	if s.inPrivateKey {
		if diagPEMEnd.Match(line) {
			s.inPrivateKey = false
		}
		return nil
	}
	if diagPEMBegin.Match(line) {
		if !diagPEMEnd.Match(line) {
			s.inPrivateKey = true
		}
		return []byte("[已脱敏: 私钥内容]\n")
	}
	line = diagSpringJSON.ReplaceAll(line, []byte("${1}[REDACTED]"))
	line = diagURLSecret.ReplaceAll(line, []byte("${1}[REDACTED]${3}"))
	line = diagBearer.ReplaceAll(line, []byte("${1}${2}[REDACTED]"))
	line = diagAuthToken.ReplaceAll(line, []byte("${1}[REDACTED]"))
	line = diagTokenPrefix.ReplaceAll(line, []byte("[REDACTED]"))
	line = redactMatch(diagQuotedFlagDbl, line, true, false)
	line = redactMatch(diagQuotedFlagSgl, line, true, false)
	line = redactMatch(diagFlagEqSecret, line, false, false)
	line = redactMatch(diagCLISpace, line, false, false)
	line = redactMatch(diagQuerySecret, line, false, false)
	line = redactMatch(diagKVSecret, line, false, true)
	line = redactMatch(diagXMLSecret, line, true, false)
	return line
}

func (s *diagSink) appendBounded(b []byte) {
	if len(b) == 0 {
		return
	}
	if len(s.head) < diagHeadLimit {
		take := min(len(b), diagHeadLimit-len(s.head))
		s.head = append(s.head, b[:take]...)
		b = b[take:]
	}
	if len(b) == 0 {
		return
	}
	if s.tail == nil {
		s.tail = make([]byte, diagTailLimit)
	}
	if len(b) >= diagTailLimit {
		if s.tailFull {
			s.omitted += int64(len(b))
		} else {
			s.omitted += int64(s.tailPos) + int64(len(b)-diagTailLimit)
		}
		copy(s.tail, b[len(b)-diagTailLimit:])
		s.tailPos = 0
		s.tailFull = true
		return
	}
	for len(b) > 0 {
		space := diagTailLimit - s.tailPos
		n := min(len(b), space)
		if s.tailFull {
			s.omitted += int64(n)
		}
		copy(s.tail[s.tailPos:], b[:n])
		s.tailPos += n
		if s.tailPos == diagTailLimit {
			s.tailPos = 0
			s.tailFull = true
		}
		b = b[n:]
	}
}

func (s *diagSink) write(b []byte) {
	if s == nil || s.closed || len(b) == 0 {
		return
	}
	for len(b) > 0 {
		if idx := bytes.IndexByte(b, '\n'); idx >= 0 {
			line := append(s.pending, b[:idx+1]...)
			s.pending = nil
			s.appendBounded(s.redactLine(line))
			b = b[idx+1:]
			continue
		}
		s.pending = append(s.pending, b...)
		b = nil
		if len(s.pending) >= diagLineCap {
			s.appendBounded(s.redactLine(s.pending))
			s.pending = nil
		}
	}
}

func (s *diagSink) bytes() []byte {
	var out bytes.Buffer
	out.Write(s.head)
	if s.omitted > 0 {
		tailBytes := s.tailPos
		if s.tailFull {
			tailBytes = diagTailLimit
		}
		fmt.Fprintf(&out, "\n\n... [已省略中间 %d KiB 输出，保留开头 %d KiB 与末尾 %d KiB] ...\n\n", (s.omitted+1023)/1024, len(s.head)/1024, (tailBytes+1023)/1024)
	}
	if s.tailFull {
		out.Write(s.tail[s.tailPos:])
		out.Write(s.tail[:s.tailPos])
	} else if s.tailPos > 0 {
		out.Write(s.tail[:s.tailPos])
	}
	return out.Bytes()
}

func (s *diagSink) close() {
	if s == nil || s.closed {
		return
	}
	s.closed = true
	if len(s.pending) > 0 {
		s.appendBounded(s.redactLine(s.pending))
		s.pending = nil
	}
	stageData := s.bytes()
	if len(stageData) == 0 {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return
	}
	var prev []byte
	if st, err := os.Lstat(s.path); err == nil {
		if !st.Mode().IsRegular() {
			return
		}
		if st.Size() <= diagLogLimit+4096 {
			prev, _ = os.ReadFile(s.path)
		}
	} else if !os.IsNotExist(err) {
		return
	}
	var combined []byte
	if len(prev)+len(stageData) <= diagLogLimit+1024 {
		combined = append(prev, stageData...)
	} else {
		keepPrev := max(0, diagHeadLimit)
		if len(prev) > keepPrev {
			prev = append([]byte("[早期阶段日志已裁剪]\n"), prev[len(prev)-keepPrev:]...)
		}
		if len(prev)+len(stageData) > diagLogLimit+1024 {
			prev = nil
		}
		combined = append(prev, stageData...)
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".diag-")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(combined)
	if err = errors.Join(err, tmp.Close()); err != nil {
		return
	}
	if err = disk.LockdownPrivateFile(tmp.Name()); err != nil {
		return
	}
	if st, err := os.Lstat(s.path); err == nil && !st.Mode().IsRegular() {
		return
	}
	_ = disk.Rename(tmp.Name(), s.path)
}

// Compare only known signatures. Never retain raw command output in the report or API.
type detector struct {
	mu       sync.Mutex
	patterns []rule
	disabled bool
	tail     string
	best     int
	sink     *diagSink
}

func (d *detector) Write(b []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := len(b)
	if d.disabled {
		return n, nil
	}
	d.sink.write(b)

	for len(b) > 0 {
		k := min(len(b), 16384)
		s := d.tail + strings.ToLower(string(b[:k]))
		b = b[k:]
		for j, rule := range d.patterns {
			if d.best != 0 && j+1 >= d.best {
				break
			}
			for _, w := range strings.Split(rule.words, "|") {
				a, z, _ := strings.Cut(w, ".*")
				if _, rest, ok := strings.Cut(s, a); ok && strings.Contains(rest, z) {
					d.best = j + 1
					break
				}
			}
		}
		d.tail = strings.Clone(s[max(0, len(s)-192):])
	}
	return n, nil
}

// Only classify during startup. Discard subsequent application output.
func WatchStartup(cmd *exec.Cmd) func(error) error {
	return WatchStartupLog(cmd, "")
}

// WatchStartupLog classifies startup output and optionally tees a bounded local 0600 log file.
func WatchStartupLog(cmd *exec.Cmd, logPath string) func(error) error {
	return WatchRuntimeStartupLog(cmd, logPath, "JAVA")
}

// WatchRuntimeStartupLog only reports known error categories to the UI.
func WatchRuntimeStartupLog(cmd *exec.Cmd, logPath, stage string) func(error) error {
	patterns := launchRules
	switch stage {
	case "PYTHON", "NODE":
		patterns = scriptLaunchRules
	default:
		stage = "JAVA"
	}
	d := &detector{patterns: patterns, sink: openDiagSink(logPath, stage+"_START")}
	cmd.Stdout = d
	cmd.Stderr = d
	return func(err error) error {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.tail = ""
		d.disabled = true
		d.sink.close()
		if err == nil || errors.Is(err, context.Canceled) {
			return err
		}
		if d.best != 0 {
			r := d.patterns[d.best-1]
			return &Diagnosis{stage, r.code, r.why, r.fix}
		}
		if strings.Contains(err.Error(), stage+"_TIMEOUT") {
			return &Diagnosis{stage, "TIMEOUT", "等待 HTTP 服务响应超时", "检查入口路径、监听地址、本机端口和启动时所需的外部服务。"}
		}
		return err
	}
}
func runCommand(ctx context.Context, cmd *exec.Cmd, stage string) error {
	return runCommandLog(ctx, cmd, stage, "")
}
func runCommandLog(ctx context.Context, cmd *exec.Cmd, stage, logPath string) error {
	isolateBuild(cmd)
	sink := openDiagSink(logPath, stage)
	d := &detector{patterns: rules, sink: sink}
	cmd.Stdout = d
	cmd.Stderr = d
	err := cmd.Run()
	d.mu.Lock()
	d.sink.close()
	d.mu.Unlock()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, exec.ErrNotFound) {
		return &Diagnosis{stage, "TOOL", "找不到构建工具", "打开环境检查，安装缺失的工具并检查 PATH。"}
	}
	if d.best != 0 {
		r := d.patterns[d.best-1]
		return &Diagnosis{stage, r.code, r.why, r.fix}
	}
	fix := map[string]string{"PYTHON": "核对当前 Python、pip 与 requirements.txt，离线构建请检查本机 wheel 目录。", "NODE": "核对 Node.js 版本、包管理器、锁文件和 package.json 中的构建脚本。", "NPM_CI": "核对 npm 版本和锁文件。", "VITE": "检查前端构建脚本及输出路径。", "MAVEN": "检查 JDK、Maven 插件和启动模块。", "GRADLE": "核对 Gradle 版本、Wrapper 与构建任务。"}
	return &Diagnosis{stage, "BUILD", "构建命令未成功完成", fix[stage]}
}
