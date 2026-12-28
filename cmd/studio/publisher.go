package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"project2app/internal/update"
)

type publication struct {
	File, Version, Public, Feed string
}

func (s *studio) publisherPaths(id string) (string, string) {
	return filepath.Join(s.home, "studio", "publisher-keys", id+".key"), filepath.Join(s.output, "update-"+id+".json")
}
func (s *studio) loadPublication() {
	s.v.Publication = nil
	id := s.v.Book.Active
	key, feed := s.publisherPaths(id)
	if d, pub, e := update.PublishedRelease(key, feed, id); e == nil {
		s.v.Publication = &publication{d.Entry.File, d.Entry.Version, pub, filepath.Base(feed)}
	}
}
func (s *studio) publishExport(ctx context.Context, name string) error {
	s.Lock()
	p := s.v.Book.current()
	item, err := p.exported(name)
	s.Unlock()
	if err != nil {
		return err
	}
	s.progress(1, "核对安装包及原始导出记录")
	if err = s.verifyExport(ctx, name); err != nil {
		return err
	}
	src := filepath.Join(s.output, item.Name)
	id, _, err := update.Identify(src, false)
	if err != nil || id != p.ID {
		return errors.New("安装包不属于当前项目")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	key, feed := s.publisherPaths(id)
	dir := filepath.Dir(key)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if st, e := os.Lstat(dir); e != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return errors.New("请检查发布密钥目录，仅当前用户可访问")
	}
	if _, e := os.Lstat(key); os.IsNotExist(e) {
		if _, e = os.Lstat(feed); !os.IsNotExist(e) {
			return errors.New("已有更新清单，请先找回原始发布密钥")
		}
		if _, e = update.CreatePublisherKey(key); e != nil {
			return e
		}
	}
	s.progress(2, "生成并核对项目签名清单")
	d, pub, err := update.PublishFeed(ctx, key, src, feed, id, item.Digest)
	if err != nil {
		return err
	}
	s.Lock()
	defer s.Unlock()
	s.v.Publication = &publication{name, d.Entry.Version, pub, filepath.Base(feed)}
	s.v.Orphans = s.scanOrphans()
	s.noteLocked("本地更新清单已生成，请单独保存发布密钥。尚未上传任何文件")
	return nil
}
