package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runcask/internal/build"
	"runcask/internal/detect"
	"runcask/internal/probe"
	"slices"
	"strings"
	"time"
)

type revision struct {
	Name, Version, When, Engine string
	Java                        int
	Choices                     detect.Choices
}

func (p *profile) remember(dir string) {
	if p.Build == "" || p.Build == "demo" {
		return
	}
	for _, item := range p.Revisions {
		if item.Name == p.Build {
			return
		}
	}
	project, e := build.ProjectAt(dir)
	if e != nil {
		return
	}
	st, e := os.Stat(filepath.Join(dir, "manifest.json"))
	if e != nil {
		return
	}
	javaVer := project.JVM()
	if !project.IsJava() {
		javaVer = 0
	}
	item := revision{p.Build, p.Version, st.ModTime().Local().Format(time.DateTime), project.Engine(), javaVer, p.Choices}
	p.Revisions = pruneMissingRevisions(append([]revision{item}, p.Revisions...), filepath.Dir(dir), p.Build)
}

// Only prune old revision entries whose build directories are already missing on disk.
func pruneMissingRevisions(list []revision, output, active string) []revision {
	for i := len(list) - 1; i >= 3; i-- {
		if list[i].Name == active {
			continue
		}
		if _, err := os.Lstat(filepath.Join(output, list[i].Name)); os.IsNotExist(err) {
			list = slices.Delete(list, i, i+1)
		}
	}
	return list
}

func (s *studio) selectBuild(p *profile, name string) error {
	if !strings.HasPrefix(name, "build-"+p.ID+"-") || filepath.Base(name) != name {
		return errors.New("构建不属于当前项目")
	}
	var target *revision
	for j := range p.Revisions {
		if p.Revisions[j].Name == name {
			target = &p.Revisions[j]
			break
		}
	}
	if target == nil {
		return errors.New("未找到该项目的构建记录")
	}
	dir := filepath.Join(s.output, name)
	if st, e := os.Lstat(dir); e != nil || !st.IsDir() {
		return errors.New("构建目录缺失或为链接，请重新构建")
	}
	if e := probe.ValidateBundle(dir); e != nil {
		return fmt.Errorf("构建文件校验失败，%w", e)
	}
	if e := build.CheckSettings(dir); e != nil {
		return e
	}
	product := p.Product
	product.Version = target.Version
	if e := product.Validate(); e != nil {
		return e
	}
	unlock, e := probe.Lock(s.root)
	if e != nil {
		return errors.New("请先停止应用并关闭占用数据目录的进程")
	}
	defer unlock()
	if e = probe.BeforeUpgrade(s.root, dir); e != nil {
		return fmt.Errorf("保留当前版本，%w", e)
	}
	p.Build = name
	p.Pending = false
	p.Version = target.Version
	p.Choices = target.Choices
	return nil
}
