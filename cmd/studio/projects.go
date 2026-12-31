package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runcask/internal/artwork"
	"runcask/internal/build"
	"runcask/internal/detect"
	"runcask/internal/release"
	"slices"
	"strings"
)

type request struct {
	ConfirmedDigest                                   string
	RetireSnapshot                                    string
	RetirePubState                                    string
	RetireTargets                                     []retireTarget
	RetireSkipped                                     []retireTarget
	RetireUnverified                                  bool
	BackupCorrupt                                     bool
	TemplateJSON                                      string
	UpdateFeed, UpdateKey                             string
	AutoUpdate                                        bool
	Sign                                              bool
	Brand                                             release.Branding
	Force                                             bool
	Choices                                           detect.Choices
	Full, Central                                     bool
	Action, ID, Project, Title, Version, Source, Icon string
	Online                                            bool
}
type artifact struct {
	Compressed         int64 `json:",omitempty"`
	Signed             bool
	Name, When, Digest string
	Bytes              int64
}
type profile struct {
	BuildDigest   string
	Reused        []string
	Revisions     []revision
	Choices       detect.Choices
	Full, Central bool
	release.Product
	Source, Build, Icon       string
	Online, Archived, Pending bool
	Exports                   []artifact
}
type catalog struct {
	Templates []projectTemplate `json:",omitempty"`
	Active    string
	Projects  []profile
}

func (c catalog) find(id string) *profile {
	for i := range c.Projects {
		if c.Projects[i].ID == id {
			return &c.Projects[i]
		}
	}
	return nil
}
func (c catalog) current() *profile { return c.find(c.Active) }
func (c catalog) copy() catalog {
	c.Projects = slices.Clone(c.Projects)
	c.Templates = slices.Clone(c.Templates)
	return c
}
func (c catalog) validate() error {
	bad := errors.New("项目清单格式异常，请保留文件并检查 studio/projects.json")
	if len(c.Projects) == 0 && c.Active == "" {
		return nil
	}
	if p := c.current(); p == nil || p.Archived {
		return bad
	}
	seen := map[string]bool{}
	for _, p := range c.Projects {
		if e := p.Validate(); e != nil {
			return e
		}
		if !filepath.IsAbs(p.Source) || seen[p.ID] {
			return bad
		}
		seen[p.ID] = true
		if p.Build == "demo" && p.ID == "C2C" {
			continue
		}
		if p.Build != "" && (!strings.HasPrefix(p.Build, "build-"+p.ID+"-") || filepath.Base(p.Build) != p.Build) {
			return bad
		}
	}
	return nil
}
func (s *studio) catalogPath() string { return filepath.Join(s.home, "studio", "projects.json") }
func (s *studio) loadCatalog() error {
	var book catalog
	b, stamp, e := catalogBytes(s.catalogPath())
	if e != nil {
		return e
	}
	s.catalogStamp = stamp
	if stamp == "absent" {
		if _, err := os.Lstat(s.replicaPath()); !os.IsNotExist(err) {
			return errors.New("项目清单缺失，请核对配置副本")
		}
		p := profile{Product: release.DefaultProduct(), Source: s.v.Source, Build: "demo"}
		if s.v.NeedsBuild {
			p.Build = ""
		}
		book = catalog{Active: p.ID, Projects: []profile{p}}
	} else if json.Unmarshal(b, &book) != nil {
		return errors.New("项目清单读取失败，原文件已保留")
	}
	if e = book.validate(); e != nil {
		return e
	}
	if len(book.Projects) == 0 {
		p := profile{Product: release.DefaultProduct(), Source: s.v.Source}
		book.Active = p.ID
		book.Projects = []profile{p}
	}
	if stamp != "absent" {
		if _, err := os.Lstat(s.replicaPath()); os.IsNotExist(err) {
			s.replicaFailed.Store(s.mirrorCatalog(b) != nil)
		} else {
			replica, offer := s.readReplica()
			s.replicaFailed.Store(offer == nil || replica.Sum != stamp)
		}
	}
	s.v.CatalogStamp = s.catalogStamp
	s.activate(book)
	return nil
}

func (s *studio) save(book catalog) error {
	if e := book.validate(); e != nil {
		return e
	}
	if s.v.Welcome && book.Active == "C2C" && len(book.Projects) == 1 && book.current().Build == "" && !book.current().Pending && book.current().Source == s.v.Source {
		book.Active = ""
		book.Projects = []profile{}
	}
	b, e := json.Marshal(book)
	if e != nil {
		return e
	}
	b = append(b, '\n')
	dst := s.catalogPath()
	if _, stamp, err := catalogBytes(dst); err != nil || stamp != s.catalogStamp {
		return errors.New("项目清单在运行期间发生变化，已停止保存。请退出后重新打开工作台")
	}
	if e = writeMetadata(dst, b); e != nil {
		return e
	}
	s.catalogStamp = catalogHash(b)
	s.replicaFailed.Store(s.mirrorCatalog(b) != nil)
	return nil
}
func (s *studio) activate(book catalog) {
	p := book.current()
	s.v.Book = book
	s.loadPublication()
	s.v.ExportChecks = nil
	s.v.BackupCheck = nil
	s.v.Interrupted = false
	s.v.RecoveryID = ""
	s.v.Risk = nil
	build.ResetDiagnosticLog(s.diagLogPath())
	s.v.HasDiagLog = false
	s.root = s.home
	if p.ID != "C2C" {
		s.root = filepath.Join(s.home, "projects", p.ID)
	}
	s.v.DataDir = s.root
	s.v.Title = p.Title
	s.v.Brand = p.Brand
	s.v.Version = p.Version
	s.v.Source = p.Source
	s.refreshBuild()
	s.v.Last = ""
	if len(p.Exports) > 0 {
		s.v.Last = filepath.Join(s.output, filepath.Base(p.Exports[0].Name))
	} else if p.Build != "" && p.Build != "demo" {
		s.v.Last = s.cfg.Bundle
	}
	s.inspect()
	s.v.Orphans = s.scanOrphans()
}

// Check availability cheaply here. Launch and export still verify the full payload.
func availableBundle(dir string) bool {
	if dir == "" {
		return false
	}
	p, err := build.ProjectAt(dir)
	if err != nil {
		return false
	}
	if p.IsPython() {
		st, e := os.Stat(filepath.Join(dir, "python-app"))
		return e == nil && st.IsDir()
	}
	if p.IsNode() {
		st, e := os.Stat(filepath.Join(dir, "node-app"))
		return e == nil && st.IsDir()
	}
	return regular(filepath.Join(dir, "app.jar"))
}

func (s *studio) refreshBuild() {
	p := s.v.Book.current()
	demo := release.Demo(s.base)
	s.v.HasDemo = availableBundle(demo)
	dir := ""
	if p.Build == "demo" && s.v.HasDemo {
		dir = demo
	}
	if p.Build != "" && p.Build != "demo" {
		candidate := filepath.Join(s.output, p.Build)
		if availableBundle(candidate) {
			dir = candidate
			p.remember(dir)
		}
	}
	s.cfg.Bundle = dir
	s.v.Payload = dir
	s.loadRuntime()
	s.v.NeedsBuild = p.Pending || dir == ""
}

func (s *studio) loadRuntime() {
	s.v.Runtime = nil
	s.v.Entry = "/login"
	if s.cfg.Bundle == "" {
		return
	}
	if p, e := build.ProjectAt(s.cfg.Bundle); e == nil {
		s.v.Runtime = &p
		if p.Adapt != nil && detect.ValidRoute(p.Adapt.Entry) {
			s.v.Entry = p.Adapt.Entry
		}
	}
}
func (s *studio) inspect() {
	p := detect.Inspect(s.v.Source, s.v.Book.current().Choices)
	if s.v.Book.Active == "C2C" && p.Ready() && p.Adapt != nil && !p.Adapt.C2C {
		p.Findings = append(p.Findings, detect.Finding{Level: "error", Code: "PROJECT_ID", File: ".", Message: "请通过添加项目导入此工程，自动分配独立标识和数据目录。"})
	}
	s.v.Scanned = &p
	s.v.Welcome = s.v.Book.Active == "C2C" && s.v.Payload == "" && s.v.NeedsBuild && s.v.Book.current().Build == "" && !p.Ready() && len(s.v.Book.Projects) == 1 && len(s.v.Book.current().Exports) == 0
	s.v.Checks = s.checks()
}
func (s *studio) editCatalog(in request) error {
	c := s.v.Book.copy()
	p := c.current()
	msg := "项目设置已保存"
	switch in.Action {
	case "switch", "unarchive", "archive":
		item := c.find(in.ID)
		if item == nil {
			return errors.New("找不到这个项目")
		}
		if in.Action == "archive" {

			item.Archived = true
			if item.ID == c.Active {
				c.Active = ""
				for _, candidate := range c.Projects {
					if !candidate.Archived {
						c.Active = candidate.ID
						break
					}
				}
				if c.Active == "" {
					return errors.New("请先添加或恢复另一个项目，再归档当前项目")
				}
			}
			msg = "已收起项目，保留源码、数据和构建记录"
		} else {
			if item.Archived && in.Action == "switch" {
				return errors.New("请先恢复归档项目")
			}
			item.Archived = false
			c.Active = item.ID
			msg = "已切换到 " + item.Title
		}
	case "add", "save":
		if _, e := in.Choices.LabelHashes(); e != nil {
			return e
		}
		src := strings.TrimSpace(in.Source)
		if strings.HasPrefix(src, "~/") {
			src = filepath.Join(os.Getenv("HOME"), src[2:])
		}
		if !filepath.IsAbs(src) {
			return errors.New("请选择项目文件夹或填写绝对路径")
		}
		src = filepath.Clean(src)
		if p.Source != src || in.Action == "add" {
			st, e := os.Stat(src)
			if e != nil || !st.IsDir() {
				return errors.New("项目文件夹不存在或没有访问权限")
			}
		}
		if in.Action == "add" {
			if s.v.Welcome && !s.v.HasDemo && !p.Pending {
				if _, err := os.Lstat(filepath.Join(s.home, "current")); os.IsNotExist(err) {
					c.Projects = nil
				}
			}
			var b [8]byte
			rand.Read(b[:])
			c.Active = "p-" + hex.EncodeToString(b[:])
			c.Projects = append(c.Projects, profile{Product: release.Product{ID: c.Active}})
			p = c.current()
			msg = "已添加项目，首次使用请先构建"
		}
		if p.Source != src || p.Choices != in.Choices {
			p.Build = ""
			p.Reused = nil
			p.BuildDigest = ""
			p.Pending = true
		}
		p.Brand = in.Brand
		p.Title = strings.TrimSpace(in.Title)
		p.Version = strings.TrimSpace(in.Version)
		p.Source = src
		p.Online = in.Online
		p.Choices = in.Choices
		p.Full = in.Full
		p.Central = in.Central
		icon := strings.TrimSpace(in.Icon)
		if strings.HasPrefix(icon, "~/") {
			icon = filepath.Join(os.Getenv("HOME"), icon[2:])
		}
		if icon != "" {
			if !filepath.IsAbs(icon) {
				return errors.New("请填写图标的绝对路径")
			}
			if _, e := artwork.ICO(icon); e != nil {
				return e
			}
		}
		p.Icon = icon
	case "selectBuild":
		p.Reused = nil
		p.BuildDigest = ""
		if err := s.selectBuild(p, in.ID); err != nil {
			return err
		}
		msg = "已切换到构建版本 " + p.Version + "，源码未改动"
	case "defaults":
		if p.ID != "C2C" {
			return errors.New("只有默认项目带有内置版本")
		}
		if !availableBundle(release.Demo(s.base)) {
			return errors.New("当前工作台未附带可用的内置演示版，已保留当前版本")
		}
		p.Choices = detect.Choices{}
		p.Build = "demo"
		p.Reused = nil
		p.BuildDigest = ""
		p.Pending = false
		msg = "已切回内置演示版本，业务数据保留"
	case "refresh":
		s.discover()
		s.loadPublication()
		s.refreshBuild()
		s.inspect()
		s.v.Orphans = s.scanOrphans()
		s.noteLocked("已重新检查本机环境")
		return nil
	default:
		return errors.New("未知项目操作")
	}
	if e := s.save(c); e != nil {
		return e
	}
	s.activate(c)
	s.v.Phase = "已停止"
	s.v.Diagnosis = nil
	s.v.Hint = ""
	s.v.Task = ""
	s.v.Picked = ""
	s.v.Total = 0
	s.noteLocked(msg)
	return nil
}
