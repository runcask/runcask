package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runcask/internal/disk"
	"runcask/internal/probe"
	"runcask/internal/release"
	"runcask/internal/update"
	"runtime"
	"strings"
	"sync"
	"time"
)

type updateView struct {
	Downloaded, DownloadSize      int64
	Digest, LastResult            string
	Source                        update.Source
	Available, Checking           bool
	Current, Target, Status, Name string
	Bytes                         int64
}
type updateAgent struct {
	dir, id string
	cancel  context.CancelFunc
	pending *update.Document
	apply   bool
	wg      sync.WaitGroup
}

func writeUpdate(dir, name string, data any) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, e := os.CreateTemp(dir, ".write-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = json.NewEncoder(f).Encode(data); e == nil {
		e = f.Sync()
	}
	if e = errors.Join(e, f.Close()); e != nil {
		return e
	}
	return disk.Rename(f.Name(), filepath.Join(dir, name))
}
func readUpdate(dir, name string, data any) bool {
	b, e := os.ReadFile(filepath.Join(dir, name))
	return e == nil && len(b) < 65536 && json.Unmarshal(b, data) == nil
}
func (s *studio) initUpdates() {
	v := &s.v.Updates
	u := &s.updates
	u.dir = filepath.Join(s.home, "studio", "updates")
	if runtime.GOOS == "windows" && s.v.Mode == "desktop" {
		var agent string
		if readUpdate(u.dir, "finished-agent.json", &agent) && filepath.Base(agent) == agent && strings.HasPrefix(agent, "agent-") && strings.HasSuffix(agent, ".exe") {
			if err := os.Remove(filepath.Join(u.dir, agent)); err == nil || os.IsNotExist(err) {
				os.Remove(filepath.Join(u.dir, "finished-agent.json"))
			}
		}
	}
	if s.v.Mode == "builder" {
		u.id = update.MacID
		u.dir = filepath.Join(u.dir, fmt.Sprintf("mac-%x", sha256.Sum256([]byte(s.base))))
		if runtime.GOOS == "windows" {
			v.Name = "Windows 打包工作台"
			v.Current = update.Version
			v.Available = false
		} else {
			v.Name = "Mac 工作台"
			v.Current = update.Version
			v.Available = runtime.GOOS == "darwin" && update.IsDistribution(s.base)
		}
	} else {
		p, e := release.InstalledProduct(s.base)
		if e != nil {
			return
		}
		u.id = p.ID
		v.Name = p.Title
		v.Current = p.Version
		v.Available = runtime.GOOS == "windows"
		if !v.Available {
			v.Status = "此应用请退出后手动替换新版 .app，保留相同项目标识即可继续使用原有数据。"
			return
		}
	}
	if !v.Available {
		if runtime.GOOS == "windows" {
			v.Status = "Windows 打包工作台请手动替换新版便携分发包，或在源码目录拉取后运行 .\\tools\\build-windows.ps1 更新。"
		} else {
			v.Status = "源码目录保留手动构建。请从完整解压的 Mac 分发包打开工作台以启用自动更新。"
		}
		return
	}
	v.Status = "尚未订阅更新"
	var src update.Source
	sourcePath := filepath.Join(u.dir, "source.json")
	if _, err := os.Lstat(sourcePath); os.IsNotExist(err) && s.v.Mode == "builder" {
		if inherited, disabled, ok := inheritMacUpdateSource(filepath.Dir(u.dir), filepath.Base(u.dir)); ok {
			if disabled {
				_ = writeUpdate(u.dir, "source.json", storedSource{Inherited: true})
			} else if writeUpdate(u.dir, "source.json", storedSource{Source: inherited, Inherited: true}) == nil {
				src = inherited
			}
		}
	}
	if src.Feed == "" {
		var saved storedSource
		if !readUpdate(u.dir, "source.json", &saved) || saved.Source.Validate() != nil {
			return
		}
		src = saved.Source
	}
	if src.Validate() != nil {
		return
	}
	v.Source = src
	v.Status = "已配置更新源"
	var last string
	if readUpdate(u.dir, "result.json", &last) {
		v.LastResult = last
	}
	if src.Auto {
		s.beginCheck()
	}
}

type storedSource struct {
	update.Source
	Inherited bool `json:"Inherited,omitempty"`
}

type macUpdatePreference struct {
	Disabled  bool          `json:"disabled,omitempty"`
	Source    update.Source `json:"source,omitempty"`
	UpdatedAt int64         `json:"updatedAt"`
}

func saveMacUpdatePreference(updatesRoot string, pref macUpdatePreference) error {
	pref.UpdatedAt = time.Now().UnixNano()
	return writeUpdate(updatesRoot, "mac-preference.json", pref)
}

// inheritMacUpdateSource carries over the user's most recent explicit Mac update
// preference when unpacking a new Runcask distribution in another directory.
// Auto-inherited copies (Inherited: true) never override explicit user choices.
// If updates were explicitly disabled, it stays disabled; if prior legacy directories
// disagree on Auto, it defaults Auto to false.
func inheritMacUpdateSource(updatesRoot, currentName string) (src update.Source, disabled bool, ok bool) {
	var pref macUpdatePreference
	hasPref := readUpdate(updatesRoot, "mac-preference.json", &pref) && pref.UpdatedAt > 0
	if hasPref && !pref.Disabled && (pref.Source.Feed == "" || pref.Source.Validate() != nil) {
		hasPref = false
	}

	entries, err := os.ReadDir(updatesRoot)
	if err != nil {
		if hasPref {
			return pref.Source, pref.Disabled, true
		}
		return update.Source{}, false, false
	}

	// If mac-preference.json exists, ignore auto-inherited copies (Inherited: true) and only
	// fall back if a non-inherited sibling source.json was modified noticeably later
	// (e.g., by an older binary unaware of mac-preference.json).
	if hasPref {
		staleByOlderClient := false
		for _, entry := range entries {
			name := entry.Name()
			if !entry.IsDir() || name == currentName || !strings.HasPrefix(name, "mac-") {
				continue
			}
			var sib storedSource
			if !readUpdate(filepath.Join(updatesRoot, name), "source.json", &sib) || sib.Inherited {
				continue
			}
			if st, err := os.Lstat(filepath.Join(updatesRoot, name, "source.json")); err == nil && st.Mode().IsRegular() {
				if st.ModTime().UnixNano() > pref.UpdatedAt+int64(time.Second) {
					staleByOlderClient = true
					break
				}
			}
		}
		if !staleByOlderClient {
			return pref.Source, pref.Disabled, true
		}
	}

	// Legacy fallback (or newer explicit edit by an older client): inspect non-inherited
	// sibling mac-* configs, including explicitly disabled empty source.json files.
	var chosen update.Source
	found := false
	sawDisabled := false
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || name == currentName || !strings.HasPrefix(name, "mac-") {
			continue
		}
		var saved storedSource
		if !readUpdate(filepath.Join(updatesRoot, name), "source.json", &saved) || saved.Inherited {
			continue
		}
		cand := saved.Source
		if cand.Feed == "" && cand.Key == "" && !cand.Auto {
			sawDisabled = true
			continue
		}
		if cand.Feed == "" || cand.Validate() != nil {
			continue
		}
		if !found {
			chosen, found = cand, true
			continue
		}
		if chosen.Feed != cand.Feed || chosen.Key != cand.Key {
			return update.Source{}, false, false
		}
		if chosen.Auto != cand.Auto {
			// Conflicting auto-install flags across prior directories: default Auto off.
			chosen.Auto = false
		}
	}
	if sawDisabled {
		return update.Source{}, true, true
	}
	if found {
		return chosen, false, true
	}
	if hasPref {
		return pref.Source, pref.Disabled, true
	}
	return update.Source{}, false, false
}
func (s *studio) updateAction(in request) error {
	v := &s.v.Updates
	u := &s.updates
	if !v.Available || s.ctx == nil || s.ctx.Err() != nil {
		return errors.New("当前工作台不支持此操作")
	}
	if in.Action == "cancelUpdate" {
		if !v.Checking || u.cancel == nil {
			return errors.New("本次检查已结束")
		}
		u.cancel()
		v.Status = "正在取消本次检查…"
		return nil
	}
	if in.Action == "disableUpdates" {
		if e := writeUpdate(u.dir, "source.json", storedSource{}); e != nil {
			return e
		}
		if s.v.Mode == "builder" {
			_ = saveMacUpdatePreference(filepath.Dir(u.dir), macUpdatePreference{Disabled: true})
		}
		if u.cancel != nil {
			u.cancel()
		}
		u.pending = nil
		v.Target = ""
		v.Bytes = 0
		v.Digest, v.LastResult = "", ""
		v.Source = update.Source{}
		v.Status = "已关闭订阅，待安装任务已取消"
		return nil
	}
	if v.Checking {
		return errors.New("正在检查更新，请稍候")
	}
	switch in.Action {
	case "saveUpdates":
		src := update.Source{Feed: strings.TrimSpace(in.UpdateFeed), Key: strings.TrimSpace(in.UpdateKey), Auto: in.AutoUpdate}
		if e := src.Validate(); e != nil {
			return e
		}
		if e := writeUpdate(u.dir, "source.json", storedSource{Source: src}); e != nil {
			return e
		}
		if s.v.Mode == "builder" {
			_ = saveMacUpdatePreference(filepath.Dir(u.dir), macUpdatePreference{Disabled: false, Source: src})
		}
		if src.Feed != v.Source.Feed || src.Key != v.Source.Key {
			v.LastResult = ""
			os.Remove(filepath.Join(u.dir, "result.json"))
		}
		v.Source = src
	case "installUpdate":
		if s.v.Busy || u.pending == nil || in.ID != u.pending.Entry.SHA256 {
			return errors.New("请停止应用并重新检查待安装版本")
		}
		u.apply = true
		s.shutdown()
		return nil
	}
	if e := v.Source.Validate(); e != nil {
		return e
	}
	s.beginCheck()
	return nil
}

// Called before serving the first request or with the Studio mutex held.
func (s *studio) beginCheck() {
	u, v := &s.updates, &s.v.Updates
	ctx, cancel := context.WithTimeout(s.ctx, 15*time.Minute)
	u.cancel = cancel
	// A withdrawn release or failed refresh must never leave an old auto-install queued.
	u.pending = nil
	v.Digest, v.Target = "", ""
	v.Bytes, v.Downloaded, v.DownloadSize = 0, 0, 0
	v.Checking = true
	v.Status = "正在检查并验证更新…"
	src, id, version, folder := v.Source, u.id, v.Current, u.dir
	u.wg.Add(1)
	go func() {
		defer u.wg.Done()
		defer cancel()
		var last time.Time
		d, e := update.FetchProgress(ctx, src, id, version, folder, func(done, total int64) {
			if done != total && time.Since(last) < 150*time.Millisecond {
				return
			}
			last = time.Now()
			s.Lock()
			defer s.Unlock()
			if ctx.Err() != nil || v.Source != src {
				return
			}
			v.Downloaded, v.DownloadSize = done, total
			v.Status = "正在下载更新…"
			if done == total {
				v.Status = "正在核对下载文件…"
			}
		})
		s.Lock()
		defer s.Unlock()
		v.Checking = false
		v.Downloaded, v.DownloadSize = 0, 0
		u.cancel = nil
		if v.Source != src || s.ctx.Err() != nil {
			return
		}
		if ctx.Err() != nil {
			v.Status = "本次更新检查已取消，订阅设置保持不变"
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				v.Status = "检查更新超时，请稍后重试"
			}
			return
		}
		if e != nil {
			v.Status = e.Error()
			return
		}
		u.pending = &d
		v.Digest = d.Entry.SHA256
		v.Target = d.Entry.Version
		v.Bytes = d.Entry.Bytes
		v.Status = "已验证发布者签名和文件摘要"
		if src.Auto {
			v.Status += "。正常退出工作台后将安装"
		}
	}()
}
func (s *studio) finishUpdates() {
	u := &s.updates
	u.wg.Wait()
	if !u.apply || u.pending == nil {
		return
	}
	d := *u.pending
	src := s.v.Updates.Source
	if runtime.GOOS == "windows" {
		if s.v.Mode != "desktop" {
			return
		}
		if e := spawnUpdateHelper(u.dir, d); e != nil {
			writeUpdate(u.dir, "result.json", "无法启动更新助手，保留原版本")
		}
		return
	}
	if s.v.Mode != "builder" || runtime.GOOS != "darwin" {
		return
	}
	err := update.ApplyMac(context.Background(), s.base, u.dir, src, d, s.v.Updates.Current)
	recordResult(u.dir, d, err)
}
func recordResult(folder string, d update.Document, e error) {
	result := "已安装 " + d.Entry.Version
	if e != nil {
		result = "上次安装未完成 · " + e.Error()
	} else {
		os.Remove(update.Package(folder, d))
	}
	writeUpdate(folder, "result.json", result)
}
func spawnUpdateHelper(dir string, d update.Document) error {
	if e := writeUpdate(dir, "pending.json", d); e != nil {
		return e
	}
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	f, e := os.Open(exe)
	if e != nil {
		return e
	}
	defer f.Close()
	temp, e := os.CreateTemp(dir, "agent-*.exe")
	if e != nil {
		return e
	}
	started := false
	defer func() {
		if !started {
			os.Remove(temp.Name())
		}
	}()
	_, e = io.Copy(temp, f)
	if e = errors.Join(e, temp.Close()); e != nil {
		return e
	}
	cmd := exec.Command(temp.Name(), "--finish-update")
	cmd.Dir = dir
	e = cmd.Start()
	started = e == nil
	return e
}
func finishWindows(exe string) {
	dir := filepath.Dir(exe)
	if filepath.Base(dir) != "updates" || filepath.Base(filepath.Dir(dir)) != "studio" || !strings.HasPrefix(filepath.Base(exe), "agent-") {
		return
	}
	root := filepath.Dir(filepath.Dir(dir))
	defer func() { _ = writeUpdate(dir, "finished-agent.json", filepath.Base(exe)) }()
	var d update.Document
	var src update.Source
	if !readUpdate(dir, "pending.json", &d) || !readUpdate(dir, "source.json", &src) {
		return
	}
	for n := 0; n < 100; n++ {
		unlock, e := probe.Lock(filepath.Join(root, "studio"))
		if e == nil {
			unlock()
			recordResult(dir, d, update.ApplyWindows(context.Background(), root, dir, src, d))
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	recordResult(dir, d, errors.New("工作台仍在运行，更新未执行"))
}
