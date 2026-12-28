package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"project2app/internal/release"
	"strings"
	"time"
)

type exportCheck struct {
	Label, When        string
	Valid, MissingSide bool
}

func (p *profile) exported(name string) (artifact, error) {
	if p != nil && filepath.Base(name) == name && strings.HasSuffix(name, ".exe") {
		for _, item := range p.Exports {
			if item.Name == name {
				return item, nil
			}
		}
	}
	return artifact{}, errors.New("找不到当前项目的导出记录")
}
func (s *studio) revealExport(name string) error {
	if _, e := s.v.Book.current().exported(name); e != nil {
		return e
	}
	path := filepath.Join(s.output, name)
	if st, e := os.Lstat(path); e != nil || !st.Mode().IsRegular() {
		return errors.New("安装包已移动、删除或被链接替换")
	}
	if os.Getenv("P2A_OPEN_BROWSER") == "0" {
		return nil
	}
	cmd := exec.Command("/usr/bin/open", "-R", path)
	if e := cmd.Start(); e != nil {
		return e
	}
	go cmd.Wait()
	return nil
}

var missingSide = errors.New("安装包内容一致，缺少校验文件")

func checkExport(ctx context.Context, dir string, item artifact) error {
	return inspectExport(ctx, dir, item, false)
}
func inspectExport(ctx context.Context, dir string, item artifact, repair bool) error {
	if filepath.Base(item.Name) != item.Name || !strings.HasSuffix(item.Name, ".exe") {
		return errors.New("文件名异常")
	}
	path := filepath.Join(dir, item.Name)
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() {
		return errors.New("安装包缺失或不是普通文件")
	}
	if st.Size() != item.Bytes {
		return errors.New("安装包大小已变化")
	}
	sum, e := release.HashContext(ctx, path)
	if e != nil {
		return e
	}
	if sum != item.Digest {
		return errors.New("安装包内容与导出记录不一致")
	}
	side := path + ".sha256"
	info, e := os.Lstat(side)
	if os.IsNotExist(e) {
		if !repair {
			return missingSide
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if after, err := os.Lstat(path); err != nil || !os.SameFile(st, after) || st.ModTime() != after.ModTime() || st.Size() != after.Size() {
			return errors.New("安装包已变化，未补写校验文件")
		}
		f, err := os.CreateTemp(dir, ".checksum-")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		_, err = f.WriteString(sum + "  " + item.Name + "\n")
		if err = errors.Join(err, f.Sync(), f.Close(), ctx.Err()); err != nil {
			return err
		}
		if err = os.Link(f.Name(), side); err != nil {
			return errors.New("无法补写校验文件，请检查同名文件或目录权限")
		}
		info, e = os.Lstat(side)
	} else if repair {
		return errors.New("校验文件已存在或不可访问，未覆盖")
	}
	if e != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return errors.New("安装包内容一致，但校验文件缺失或异常")
	}
	b, e := os.ReadFile(side)
	if e != nil || strings.TrimRight(string(b), "\r\n") != sum+"  "+item.Name {
		return errors.New("安装包内容一致，但校验文件不匹配")
	}
	after, e := os.Lstat(path)
	if e != nil || !os.SameFile(st, after) || st.ModTime() != after.ModTime() || st.Size() != after.Size() {
		return errors.New("校验期间文件发生变化，请重试")
	}
	return ctx.Err()
}
func (s *studio) verifyAll(ctx context.Context) error {
	s.Lock()
	items := s.v.Book.current().Exports
	s.Unlock()
	failures := 0
	for i, item := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		s.progress(i+1, "校验 "+item.Name)
		if err := s.verifyExport(ctx, item.Name); err != nil {
			failures++
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if failures > 0 {
		return fmt.Errorf("EXPORT_CHECK 共 %d 个安装包，%d 个异常。请查看「最近导出」", len(items), failures)
	}
	s.note(fmt.Sprintf("已校验 %d 个安装包，全部通过", len(items)))
	return nil
}
func (s *studio) verifyExport(ctx context.Context, name string) error {
	return s.checkOne(ctx, name, false)
}
func (s *studio) checkOne(ctx context.Context, name string, repair bool) error {
	s.Lock()
	item, e := s.v.Book.current().exported(name)
	s.Unlock()
	if e != nil {
		return e
	}
	e = inspectExport(ctx, s.output, item, repair)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.Lock()
	defer s.Unlock()
	if s.v.ExportChecks == nil {
		s.v.ExportChecks = map[string]exportCheck{}
	}
	result := exportCheck{Label: "校验通过", When: time.Now().Format("15:04:05"), Valid: e == nil}
	if e != nil {
		result.Label = e.Error()
		result.MissingSide = errors.Is(e, missingSide)
	}
	s.v.ExportChecks[name] = result
	if e != nil {
		return fmt.Errorf("EXPORT_CHECK %w", e)
	}
	s.noteLocked(name + " 已通过 SHA-256 和校验文件检查")
	return nil
}
