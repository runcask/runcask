package main

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"

	"runcask/internal/artwork"
	"runcask/internal/audit"
	"runcask/internal/build"
	"runcask/internal/detect"
	"runcask/internal/jvm"
	"runcask/internal/probe"
	"runcask/internal/release"
	"runcask/internal/update"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed index.html
var page string

//go:embed studio.css
var styles string

//go:embed studio.js
var script string

//go:embed guided.js
var guided string

func init() {
	page = strings.NewReplacer("__CSS__", styles, "__SCRIPT__", script+"\n"+guided).Replace(page)
}

type view struct {
	CatalogStamp, StudioVersion, SampleDir, Platform, CacheEngine string
	Welcome, HasDemo                                              bool
	Publication                                                   *publication
	PublicationError                                              string
	CatalogRecovery                                               *catalogOffer
	ReplicaFailed                                                 bool
	Updates                                                       updateView
	BackupCheck                                                   *probe.BackupCheck
	RecoveryID                                                    string
	Interrupted                                                   bool
	CanSign, CanExportMacOS                                       bool
	Brand                                                         release.Branding
	Install                                                       []string
	CorruptInstall                                                []string
	Risk                                                          *audit.Report
	RiskScope                                                     string
	ExportChecks                                                  map[string]exportCheck
	Orphans                                                       []orphan
	RetireSnapshot                                                string
	RetireCandidates                                              []retireTarget
	CancelID                                                      string
	Estimate                                                      packEstimate
	Diagnosis                                                     *build.Diagnosis
	Runtime                                                       *detect.Project
	Entry                                                         string
	Book                                                          catalog
	Version, DataDir, Hint, Task, Stage, Picked                   string
	Step, Total                                                   int
	Elapsed                                                       int64
	Checks                                                        []check
	Title, Source, Phase, URL, Message, Last, Mode, Payload       string
	NeedsBuild                                                    bool
	Scanned                                                       *detect.Project
	History, Backups                                              []string
	Busy, HasData, HasDiagLog                                     bool
}
type studio struct {
	catalogStamp  string
	orphanSig     string
	pubStatus     publicationStatus
	retireSnap    *retireSnapshot
	replicaFailed atomic.Bool
	updates       updateAgent
	sync.Mutex
	home               string
	began              time.Time
	configError        error
	v                  view
	cfg                probe.Config
	root, base, output string
	ctx                context.Context
	shutdown, stop     context.CancelFunc
}

func open(path string) {
	if os.Getenv("P2A_OPEN_BROWSER") == "0" {
		return
	}
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command(filepath.Join(os.Getenv("SystemRoot"), "explorer.exe"), path)
	} else {
		cmd = exec.Command("/usr/bin/open", path)
	}
	if cmd.Start() == nil {
		go cmd.Wait()
	}
}
func (s *studio) diagLogPath() string {
	base := s.home
	if base == "" {
		base = s.root
	}
	if base == "" {
		return ""
	}
	return filepath.Join(base, "studio", "last-diagnostic.log")
}
func (s *studio) noteLocked(msg string) {
	s.v.Message = msg
	s.v.History = append([]string{time.Now().Format("15:04:05") + "  " + msg}, s.v.History...)
	if len(s.v.History) > 50 {
		s.v.History = s.v.History[:50]
	}
}
func (s *studio) note(msg string) { s.Lock(); defer s.Unlock(); s.noteLocked(msg) }
func (s *studio) enableCancel(cancel context.CancelFunc) {
	var b [12]byte
	rand.Read(b[:])
	s.stop = cancel
	s.v.CancelID = hex.EncodeToString(b[:])
}
func (s *studio) work(ctx context.Context, in request) error {
	action, id, sign := in.Action, in.ID, in.Sign
	switch action {
	case "start":
		s.Lock()
		cfg := s.cfg
		root := s.root
		s.Unlock()
		cfg.LogFile = s.diagLogPath()
		return probe.Persistent(ctx, cfg, root, s.note, func(addr string) {
			build.ResetDiagnosticLog(cfg.LogFile)
			s.Lock()
			if ctx.Err() != nil {
				s.Unlock()
				return
			}
			s.v.CancelID = ""
			s.v.HasDiagLog = false
			s.v.URL = addr
			entry := s.v.Entry
			s.v.Phase = "运行中"
			s.noteLocked("服务已就绪，数据会保存在本机")
			s.Unlock()
			open(addr + entry)
		})
	case "verifyBackup":
		result, e := probe.VerifyBackup(ctx, s.root, id, s.cfg.Bundle)
		if e != nil {
			return e
		}
		s.Lock()
		defer s.Unlock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.v.BackupCheck = &result
		s.noteLocked("备份校验通过，与当前应用兼容")
		return nil
	case "recoverData":
		if e := probe.RecoverInterrupted(s.root, id); e != nil {
			return e
		}
		s.note("已找回中断前的原数据，备份已保留")
		return nil
	case "backup", "restore", "reset":
		saved, e := probe.ManageContext(ctx, s.root, action, id, s.cfg.Bundle, func() error {
			s.Lock()
			defer s.Unlock()
			if err := ctx.Err(); err != nil {
				return err
			}
			s.v.CancelID = ""
			s.noteLocked("准备完成，正在切换数据目录")
			return nil
		})
		if e == nil {
			if saved == "" {
				s.note("恢复完成")
			} else {
				s.note("操作完成，保留备份 " + saved)
			}
		}
		return e
	case "choose":
		picked, e := chooseFolder(ctx)
		if e != nil {
			s.note("未选择文件夹，可直接粘贴路径")
			return nil
		}
		s.Lock()
		s.v.Picked = picked
		s.noteLocked("已选择文件夹")
		s.Unlock()
		return nil
	case "installTools":
		return s.installWithOptions(ctx, id, in.BackupCorrupt)
	case "auditSource", "auditBundle":
		source := action == "auditSource"
		dir := s.cfg.Bundle
		if source {
			dir = s.v.Source
		}
		if dir == "" {
			return errors.New("请先构建")
		}
		var labels []string
		if source {
			s.Lock()
			if p := s.v.Book.current(); p != nil {
				labels, _ = p.Choices.LabelHashes()
			}
			s.Unlock()
		}
		risk, e := audit.Scan(ctx, dir, source, labels...)
		if e != nil {
			return e
		}
		s.Lock()
		s.v.Risk = &risk
		s.v.RiskScope = map[bool]string{true: "源码预检", false: "当前构建"}[source]
		s.noteLocked(fmt.Sprintf("检查了 %d 份资源，发现 %d 项风险和 %d 项提示", risk.Scanned, risk.Blocked, risk.Warnings))
		s.Unlock()
		if !source {
			return risk.Check()
		}
		return nil
	case "publishFeed":
		return s.publishExport(ctx, id)
	case "retire":
		return s.retire(ctx, retireConfirm{
			Targets:    in.RetireTargets,
			Skipped:    in.RetireSkipped,
			Unverified: in.RetireUnverified,
			PubState:   in.RetirePubState,
		})
	case "verifyAll":
		return s.verifyAll(ctx)
	case "repairChecksum":
		return s.checkOne(ctx, id, true)
	case "verifyExport":
		return s.verifyExport(ctx, id)
	case "scan", "build", "export", "exportMacOS", "publish":
		if s.v.Mode != "builder" {
			return errors.New("接收端不提供源码构建")
		}
		return s.produceMode(ctx, action, id, sign)
	}
	return errors.New("不支持的操作")
}
func (s *studio) do(action, id string) error { return s.dispatch(request{Action: action, ID: id}) }
func (s *studio) dispatch(in request) error {
	action, id := in.Action, in.ID
	s.Lock()
	defer s.Unlock()
	if in.Project != "" && in.Project != s.v.Book.Active {
		return errors.New("项目已在另一窗口切换，请核对当前项目后重试")
	}
	switch action {
	case "saveUpdates", "checkUpdates", "cancelUpdate", "disableUpdates", "installUpdate":
		return s.updateAction(in)
	}
	if action == "cancelTask" {
		if !s.v.Busy || s.stop == nil || id == "" || id != s.v.CancelID {
			return errors.New("任务已结束或已切换，请刷新状态")
		}
		s.v.Phase = "取消中"
		s.v.CancelID = ""
		s.noteLocked("已请求取消，正在清理临时文件和进程")
		s.stop()
		return nil
	}
	if action == "stop" && s.stop != nil && s.v.URL != "" {
		s.v.Phase = "停止中"
		s.stop()
		return nil
	}
	if action == "quit" && !s.v.Busy {
		s.updates.apply = s.v.Updates.Source.Auto
		s.shutdown()
		return nil
	}
	if action == "folder" {
		if e := os.MkdirAll(s.root, 0700); e != nil {
			return e
		}
		open(s.root)
		return nil
	}
	if action == "openDiagLog" {
		p := s.diagLogPath()
		if st, e := os.Lstat(p); e != nil || !st.Mode().IsRegular() || st.Size() == 0 {
			return errors.New("当前没有可查看的本机原始日志")
		}
		open(p)
		return nil
	}
	if action == "show" && s.v.Last != "" {
		open(s.output)
		return nil
	}
	if s.v.Busy {
		return errors.New("请先停止服务或等待当前任务结束")
	}
	if action == "recoverCatalog" && s.v.Mode == "builder" && s.configError != nil {
		return s.restoreCatalog(id)
	}
	if s.configError != nil {
		return s.configError
	}
	if s.v.Mode == "builder" {
		switch action {
		case "importTemplate", "addTemplate", "replaceTemplate", "deleteTemplate":
			return s.changeTemplate(in)
		case "add", "save", "selectBuild", "switch", "archive", "unarchive", "defaults", "refresh":
			return s.editCatalog(in)
		case "installTools":
			if len(s.v.Install) == 0 || id != strings.Join(s.v.Install, ",") {
				return errors.New("请重新确认当前安装清单")
			}
			if len(s.v.CorruptInstall) > 0 && !in.BackupCorrupt {
				return fmt.Errorf("检测到校验异常的组件（%s），请先确认「备份异常文件并重新下载」后再继续", strings.Join(s.v.CorruptInstall, "、"))
			}
		case "publisherFolder":
			if s.v.Publication == nil {
				return errors.New("请先生成此项目的更新清单")
			}
			key, _ := s.publisherPaths(s.v.Book.Active)
			if st, e := os.Lstat(filepath.Dir(key)); e != nil || !st.IsDir() {
				return errors.New("密钥目录异常")
			}
			open(filepath.Dir(key))
			return nil
		case "retire":
			if in.Project == "" || in.ID != s.catalogStamp {
				return errors.New("项目清单已变化，请重新检查")
			}
			if in.RetireSnapshot != "" {
				if s.retireSnap == nil || s.retireSnap.ID != in.RetireSnapshot || s.retireSnap.Project != in.Project || s.retireSnap.Stamp != s.catalogStamp {
					return errors.New("待清理文件列表已更新，请重新核对后再确认")
				}
				resolved, err := confirmFromSnapshot(s.retireSnap, in.RetireUnverified)
				if err != nil {
					return err
				}
				in.RetireTargets = resolved.Targets
				in.RetireSkipped = resolved.Skipped
				in.RetireUnverified = resolved.Unverified
				in.RetirePubState = resolved.PubState
			} else if len(in.RetireTargets) == 0 {
				return errors.New("请先核对待清理文件列表后再确认整理")
			}
		case "revealExport":
			return s.revealExport(id)
		case "verifyAll":
			if len(s.v.Book.current().Exports) == 0 {
				return errors.New("当前项目还没有导出记录")
			}
			s.v.ExportChecks = nil
		case "publishFeed":
			item, e := s.v.Book.current().exported(id)
			if e != nil || in.Project != s.v.Book.Active || in.ConfirmedDigest == "" || in.ConfirmedDigest != item.Digest {
				return errors.New("请重新核对要发布的项目和安装包")
			}
		case "verifyExport", "repairChecksum":
			if _, e := s.v.Book.current().exported(id); e != nil {
				return e
			}
			delete(s.v.ExportChecks, id)
		case "report":
			if s.v.Payload == "" || !regular(s.v.Payload+".html") {
				return errors.New("当前版本没有本机构建报告")
			}
			open(s.v.Payload + ".html")
			return nil
		case "start":
			s.refreshBuild()
			if s.cfg.Bundle == "" {
				return errors.New("请先构建当前项目")
			}
		case "scan":
			if id != "" && filepath.Clean(id) != s.v.Source {
				return errors.New("请在项目管理中添加新目录或保存修改")
			}
			id = s.v.Source
		case "build", "publish":
			if s.v.Book.current().Online {
				id = "online"
			} else {
				id = "offline"
			}
			if in.Force {
				id = "full-" + id
			}
		}
	} else if action == "retire" || action == "installTools" || action == "auditSource" || action == "auditBundle" || action == "choose" || action == "publish" || action == "exportMacOS" || action == "verifyExport" || action == "verifyAll" || action == "repairChecksum" || action == "publishFeed" {
		return errors.New("接收端不支持此操作")
	}
	if action == "recoverData" {
		chosen, blocked := probe.Interrupted(s.root)
		if !blocked || id == "" || chosen != id {
			return errors.New("未发现唯一可找回的原数据，请重新检查")
		}
	}
	if (action == "restore" || action == "verifyBackup") && (s.cfg.Bundle == "" || id == "") {
		return errors.New("请先选择应用版本和备份")
	}
	name := map[string]string{"retire": "正在核对旧产物", "recoverData": "正在找回原数据", "verifyBackup": "正在校验备份", "installTools": "配置开发工具", "auditSource": "检查源码中的敏感信息", "auditBundle": "检查已构建资源", "verifyExport": "校验安装包", "publishFeed": "生成签名更新清单", "verifyAll": "批量校验安装包", "repairChecksum": "补写校验文件", "choose": "选择目录", "publish": "构建并导出", "start": "启动中", "reset": "重置中", "restore": "恢复中", "backup": "备份中", "scan": "扫描中", "build": "构建中", "export": "打包中", "exportMacOS": "导出 macOS 应用"}[action]
	if name == "" {
		return errors.New("无效操作")
	}
	if (action == "export" || action == "exportMacOS") && s.v.NeedsBuild {
		return errors.New("请先成功构建扫描的源码")
	}

	if action == "reset" && id != "RESET" {
		return errors.New("请确认重置")
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.v.CancelID = ""
	switch action {
	case "backup", "restore", "reset", "build", "publish", "export", "exportMacOS", "start", "verifyExport", "repairChecksum", "verifyAll", "publishFeed", "auditSource", "auditBundle", "verifyBackup":
		s.enableCancel(cancel)
	}
	s.v.Busy = true
	s.began = time.Now()
	s.v.Elapsed = 0
	s.v.Hint = ""
	s.v.Diagnosis = nil
	s.v.Picked = ""
	if action == "build" || action == "publish" || action == "start" {
		build.ResetDiagnosticLog(s.diagLogPath())
		s.v.HasDiagLog = false
	}
	if action == "auditSource" || action == "auditBundle" || action == "scan" || action == "build" || action == "publish" {
		s.v.Risk = nil
	}
	switch action {
	case "verifyBackup", "build", "publish", "restore", "reset", "recoverData", "start":
		s.v.BackupCheck = nil
	}
	s.v.Task = action
	s.v.Stage = name
	s.v.Step = 0
	s.v.Total = map[string]int{"installTools": len(s.v.Install), "publishFeed": 2, "build": 6, "export": 5, "exportMacOS": 5, "publish": 11}[action]
	if action == "verifyAll" {
		s.v.Total = len(s.v.Book.current().Exports)
	}
	s.v.Phase = name
	s.noteLocked(name)
	in.ID = id
	go func() {
		err := s.work(ctx, in)
		cancel()
		s.Lock()
		defer s.Unlock()
		s.stop = nil
		s.v.CancelID = ""
		s.v.Busy = false
		s.v.Elapsed = int64(time.Since(s.began).Seconds())
		s.v.URL = ""
		stopping := s.v.Phase == "停止中"
		cancelling := s.v.Phase == "取消中"
		if stopping && errors.Is(err, context.Canceled) {
			err = nil
		}
		s.v.Phase = "已停止"
		if errors.Is(err, context.Canceled) || cancelling && (err != nil || action == "start") {
			if action == "build" || action == "publish" || action == "start" {
				build.ResetDiagnosticLog(s.diagLogPath())
			}
			s.v.Total = 0
			s.v.Stage = ""
			s.v.Phase = "已取消"
			if action == "backup" || action == "restore" || action == "reset" {
				s.noteLocked("已取消，当前数据未切换。已完成的备份已保留")
			} else {
				s.noteLocked("任务已取消，已完成的构建和安装包保留")
			}
		} else if err != nil {
			s.v.Phase = "操作失败"
			var d *build.Diagnosis
			if errors.As(err, &d) {
				s.v.Diagnosis = d
				s.noteLocked(d.Stage + " · " + d.Cause)
			} else {
				s.v.Hint = remedy(err)
				s.noteLocked(err.Error())
			}
		} else if s.v.Total > 0 {
			if action == "build" || action == "publish" {
				build.ResetDiagnosticLog(s.diagLogPath())
			}
			s.v.Step = s.v.Total
			s.v.Stage = "已完成"
		} else if action == "start" {
			build.ResetDiagnosticLog(s.diagLogPath())
			s.noteLocked("服务已关闭，数据保留在本机")
		}
		s.v.HasDiagLog = regular(s.diagLogPath())
	}()
	return nil
}
func (s *studio) quitFromTray() bool {
	s.Lock()
	defer s.Unlock()
	if s.v.Busy && s.v.Task != "start" {
		return false
	}
	s.updates.apply = s.v.Updates.Source.Auto
	if s.v.Busy && s.stop != nil {
		s.v.Phase = "停止中"
		s.stop()
	}
	s.shutdown()
	return true
}
func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(update.Version)
		return
	}
	exe, e := os.Executable()
	if e == nil && runtime.GOOS == "windows" && len(os.Args) == 2 && os.Args[1] == "--finish-update" {
		finishWindows(exe)
		return
	}
	if e != nil {
		panic(e)
	}
	exeDir := filepath.Dir(exe)
	mode, base := resolveStudioMode(exeDir, os.Args[1:])
	s := new(studio)
	s.v.Phase = "已停止"
	s.v.StudioVersion = update.Version
	s.v.Platform = runtime.GOOS
	s.v.Title = release.DefaultProduct().Title
	s.v.Mode = mode
	if mode == "desktop" {
		product, err := release.InstalledProduct(base)
		if err != nil {
			panic(err)
		}
		s.v.Brand = product.Brand
		s.v.Title = product.Title
		s.v.Version = product.Version
		if runtime.GOOS == "windows" {
			s.root = filepath.Dir(base)
			s.v.CacheEngine = "Garnet 2.2"
			s.cfg = probe.Config{Bundle: filepath.Join(base, "app"), JavaHome: filepath.Join(base, "runtime/java"), MySQLHome: filepath.Join(base, "runtime/mysql"), Cache: filepath.Join(base, "runtime/garnet/GarnetServer.exe"), Garnet: true, Dotnet: filepath.Join(base, "runtime/dotnet")}
		} else {
			if d := os.Getenv("RUNCASK_DATA"); d != "" {
				s.root = d
			} else if d := os.Getenv("P2A_DATA"); d != "" {
				s.root = d
			} else {
				home, _ := os.UserHomeDir()
				s.root = filepath.Join(home, "Library", "Application Support", "Runcask-Apps", product.ID)
			}
			s.v.CacheEngine = "Redis"
			javaHome := filepath.Join(base, "runtime", "java")
			if regular(filepath.Join(javaHome, "Contents", "Home", "bin", "java")) {
				javaHome = filepath.Join(javaHome, "Contents", "Home")
			}
			s.cfg = probe.Config{Bundle: filepath.Join(base, "app"), MySQLHome: os.Getenv("P2A_MYSQL"), Cache: os.Getenv("P2A_REDIS")}
			s.discover()
			if rt, err := build.ProjectAt(s.cfg.Bundle); err == nil && rt.IsJava() {
				s.cfg.JavaHome = jvm.Home(rt.JVM(), javaHome)
			}
		}
		s.v.DataDir = s.root
		s.loadRuntime()
	} else {
		s.root = builderDataRoot()
		if d := os.Getenv("RUNCASK_DATA"); d != "" {
			s.root = d
		} else if d := os.Getenv("P2A_DATA"); d != "" {
			s.root = d
		}
		s.output = filepath.Join(base, "local", "exports")
		sample := filepath.Join(base, "examples", "gradle-shop")
		if regular(filepath.Join(sample, "build.gradle")) && regular(filepath.Join(sample, "seeds", "visits.sql")) {
			s.v.SampleDir = sample
		}
		s.cfg = probe.Config{Bundle: release.Demo(base)}
		s.v.Source = filepath.Join(s.root, "unconfigured")
		for env, target := range map[string]*string{"P2A_JAVA": &s.cfg.JavaHome, "P2A_MYSQL": &s.cfg.MySQLHome, "P2A_REDIS": &s.cfg.Cache} {
			if val := os.Getenv(env); val != "" {
				*target = val
			}
		}
		s.v.Payload = s.cfg.Bundle
		if !regular(filepath.Join(s.cfg.Bundle, "manifest.json")) {
			s.v.NeedsBuild = true
		}
		s.v.Mode = "builder"
		s.v.CacheEngine = "Redis"
		if runtime.GOOS == "windows" {
			s.v.CacheEngine = "Garnet 2.2"
		}
		s.v.CanSign = release.SigningReady()
		s.v.CanExportMacOS = release.HasMacLauncher(filepath.Join(base, "bin"))

		if v := os.Getenv("P2A_C2C"); v != "" {
			s.v.Source = v
			s.v.NeedsBuild = true
		}
	}
	s.base = base
	s.home = s.root
	if e = os.MkdirAll(s.root, 0700); e != nil {
		panic(e)
	}
	// A loopback listener is also the single-instance lock for the control panel.
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		panic(e)
	}
	host := l.Addr().String()
	origin := "http://" + host
	done, e := probe.Lock(filepath.Join(s.root, "studio"))
	link := filepath.Join(s.root, "studio", "url")
	if e != nil {
		b, _ := os.ReadFile(link)
		if strings.HasPrefix(string(b), "http://127.0.0.1:") {
			if os.Getenv("P2A_PANEL") == "native" {
				fmt.Println("Runcask Studio", string(b))
			} else {
				open(string(b))
			}
		}
		return
	}
	defer done()
	gate, err := newPanelGate(origin, link)
	if err != nil {
		panic("工作台无法写入本机启动入口")
	}
	launchURL := origin + gate.ticket
	defer os.Remove(link)
	ctx, end := signal.NotifyContext(context.Background(), os.Interrupt)
	defer end()
	s.ctx, s.shutdown = context.WithCancel(ctx)
	if s.v.Mode == "builder" {
		s.discover()
		if err := s.loadCatalog(); err != nil {
			s.configError = err
			s.v.CatalogRecovery = s.offerCatalog()
			s.v.Phase = "配置异常"
			s.note("无法读取项目清单，已保留原文件。请检查数据目录内的 studio/projects.json")
		} else {
			s.note("本机工作台已就绪")
		}
	} else {
		s.note("本机工作台已就绪")
	}
	s.initUpdates()
	key := make([]byte, 24)
	rand.Read(key)
	nonce := hex.EncodeToString(key)

	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Frame-Options", "DENY")
		if r.Host != host || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.Error(w, "Forbidden", 403)
			return
		}
		if !gate.allow(w, r, nonce) {
			return
		}
		if r.URL.Path == "/mark/"+nonce && r.Method == "GET" {
			s.Lock()
			maker := s.v.Mode == "builder"
			icon := ""
			if maker {
				if p := s.v.Book.current(); p != nil {
					icon = p.Icon
				}
			}
			s.Unlock()
			var ico []byte
			var err error
			if maker {
				ico, err = artwork.ICO(icon)
			} else {
				file := filepath.Join(s.base, "product.ico")
				if f, e := os.Open(file); e == nil {
					ico, err = io.ReadAll(io.LimitReader(f, 512<<10))
					f.Close()
				}
			}
			if err != nil || len(ico) < 30 || string(ico[22:30]) != "\x89PNG\r\n\x1a\n" {
				ico, _ = artwork.ICO("")
			}
			w.Header().Set("Content-Type", "image/png")
			w.Write(ico[22:])
			return
		}
		if r.URL.Path == "/" && r.Method == "GET" {
			w.Header().Set("Content-Type", "text/html;charset=utf-8")
			io.WriteString(w, strings.ReplaceAll(page, "__TOKEN__", nonce))
			return
		}
		if r.URL.Path != "/api" || r.Method != "POST" || r.Header.Get("Origin") != origin || r.Header.Get("X-Studio") != nonce {
			http.Error(w, "Forbidden", 403)
			return
		}
		var input request
		if json.NewDecoder(io.LimitReader(r.Body, 128<<10)).Decode(&input) != nil {
			http.Error(w, "bad request", 400)
			return
		}
		if input.Action == "previewSQL" || input.Action == "trialSQL" {
			trial := input.Action == "trialSQL"
			sqlCtx, cancel := context.WithTimeout(r.Context(), 150*time.Second)
			defer cancel()
			stopParent := context.AfterFunc(s.ctx, cancel)
			defer stopParent()
			s.Lock()
			allowed := s.v.Mode == "builder" && !s.v.Busy && s.v.Book.Active == input.Project
			cfg := s.cfg
			if allowed {
				s.v.Busy = true
				s.began = time.Now()
				s.v.Elapsed = 0
				s.v.Total = 0
				s.v.Task = input.Action
				s.v.Diagnosis = nil
				s.v.Hint = ""
				s.v.Phase = "预览 SQL"
				if trial {
					s.enableCancel(cancel)
					s.v.Phase = "临时试导入"
				}
				s.noteLocked(s.v.Phase)
			}
			s.Unlock()
			if !allowed {
				http.Error(w, "请等待工作台空闲并确认当前项目", 409)
				return
			}

			data, files, err := detect.PreviewSQL(strings.TrimSpace(input.Source), input.Choices)
			if err == nil && trial && sqlCtx.Err() == nil {
				if data.DBKind == "h2" || data.DBKind == "sqlite" || data.DBKind == "postgresql" {
					data.Tables, err = probe.TrialEmbedded(sqlCtx, cfg, data, files)
				} else {
					data.Tables, err = probe.TrialSQL(sqlCtx, cfg, data.Database, files)
				}
				data.Trial = err == nil
			}
			s.Lock()
			s.v.Busy = false
			s.v.CancelID = ""
			s.stop = nil
			s.v.Phase = "已停止"
			if sqlCtx.Err() != nil {
				s.v.Phase = "已取消"
				err = errors.New("SQL 操作已取消，未修改现有数据库")
				if errors.Is(sqlCtx.Err(), context.DeadlineExceeded) {
					err = errors.New("SQL 操作超时，未修改现有数据库")
				}
				s.noteLocked(err.Error())
			} else if err != nil {
				s.noteLocked("SQL 操作未通过，请查看项目设置中的提示")
			} else if trial {
				s.noteLocked("试导入通过，临时数据库已清理")
			} else {
				s.noteLocked("已读取 SQL 执行顺序")
			}
			s.Unlock()
			if err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(data)
			return
		}
		if input.Action != "" {
			if e := s.dispatch(input); e != nil {
				http.Error(w, e.Error(), 409)
				return
			}
		}
		var (
			needOrphanScan bool
			scanHome       string
			scanOutput     string
			scanBook       catalog
			scanStamp      string
		)
		s.Lock()
		if !s.v.Busy && s.v.Mode == "builder" && s.configError == nil && s.v.Book.current() != nil {
			sig := outputSignatureFor(s.home, s.output, s.v.Book, s.pubStatus, s.catalogStamp)
			if sig != s.orphanSig {
				needOrphanScan = true
				scanHome = s.home
				scanOutput = s.output
				scanBook = s.v.Book.copy()
				scanStamp = s.catalogStamp
			}
		}
		s.Unlock()
		if needOrphanScan {
			livePub := inspectPublication(scanHome, scanOutput, scanBook.Active)
			orphans, candidates := buildRetireSnapshotStatus(r.Context(), scanOutput, scanBook, livePub)
			newSig := outputSignatureFor(scanHome, scanOutput, scanBook, livePub, scanStamp)
			s.Lock()
			if !s.v.Busy && s.catalogStamp == scanStamp && s.v.Book.Active == scanBook.Active {
				s.applyPublicationLocked(livePub)
				s.applyRetireSnapshotLocked(orphans, candidates, newSig)
			}
			s.Unlock()
		}
		s.Lock()
		defer s.Unlock()
		if s.v.Busy {
			s.v.Elapsed = int64(time.Since(s.began).Seconds())
		}
		if s.v.Mode == "builder" {
			s.v.ReplicaFailed = s.replicaFailed.Load()
			s.v.Estimate.Free, s.v.Estimate.Known = release.FreeBytes(s.output)
		}
		s.v.Backups = probe.Backups(s.root)
		if !s.v.Busy {
			s.v.CatalogStamp = s.catalogStamp
			s.v.RecoveryID, s.v.Interrupted = probe.Interrupted(s.root)
		}
		_, e := os.Stat(filepath.Join(s.root, "current", "state.bin"))
		s.v.HasData = e == nil
		s.v.HasDiagLog = !s.v.Busy && regular(s.diagLogPath())
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(s.v)
	})}
	go func() {
		if e := server.Serve(l); e != http.ErrServerClosed {
			s.shutdown()
		}
	}()
	if os.Getenv("P2A_PANEL") == "native" {
		fmt.Println("Runcask Studio", launchURL)
	} else {
		open(launchURL)
	}
	if runtime.GOOS == "windows" {
		trayTitle := s.v.Title
		trayIcon := filepath.Join(s.base, "product.ico")
		if s.v.Mode == "builder" {
			trayTitle = "Runcask 打包工作台"
			if !regular(trayIcon) {
				trayIcon = ""
			}
		}
		stopTray := startTray(trayTitle, trayIcon, func() { gate.Lock(); link := gate.origin + gate.ticket; gate.Unlock(); open(link) }, s.quitFromTray)
		defer stopTray()
		if s.v.Mode == "desktop" && os.Getenv("P2A_AUTO_START") != "0" {
			s.do("start", "")
		}
	} else if s.v.Mode == "desktop" && os.Getenv("P2A_AUTO_START") != "0" {
		s.do("start", "")
	}
	<-s.ctx.Done()
	for {
		s.Lock()
		busy := s.v.Busy
		s.Unlock()
		if !busy {
			break
		}
		time.Sleep(time.Millisecond * 200)
	}
	server.Shutdown(context.Background())
	s.finishUpdates()
}
