package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"project2app/internal/disk"
	"time"
)

type catalogOffer struct {
	ID, When, Title     string
	Projects, Templates int
}
type catalogReplica struct {
	When, Sum string
	Data      []byte
}

func catalogHash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func (s *studio) replicaPath() string {
	return filepath.Join(s.home, "studio", "projects.recovery.json")
}
func catalogBytes(path string) ([]byte, string, error) {
	st, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return nil, "absent", nil
	}
	if e != nil || !st.Mode().IsRegular() {
		return nil, "", errors.New("清单路径异常，请检查文件权限或链接")
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return nil, "", e
	}
	return b, catalogHash(b), nil
}
func writeMetadata(path string, b []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".projects-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(b); e == nil {
		e = f.Sync()
	}
	if e = errors.Join(e, f.Close()); e != nil {
		return e
	}
	return disk.Rename(f.Name(), path)
}
func (s *studio) mirrorCatalog(b []byte) error {
	data, e := json.Marshal(catalogReplica{time.Now().Format(time.DateTime), catalogHash(b), b})
	if e != nil {
		return e
	}
	dst := s.replicaPath()
	if st, err := os.Lstat(dst); err == nil && !st.Mode().IsRegular() {
		return errors.New("配置副本路径异常")
	}
	return writeMetadata(dst, data)
}
func (s *studio) readReplica() (catalogReplica, *catalogOffer) {
	var r catalogReplica
	var c catalog
	raw, stamp, e := catalogBytes(s.replicaPath())
	if e != nil || json.Unmarshal(raw, &r) != nil || catalogHash(r.Data) != r.Sum || json.Unmarshal(r.Data, &c) != nil || c.validate() != nil {
		return r, nil
	}
	title := "尚未导入项目"
	if p := c.current(); p != nil {
		title = p.Title
	}
	return r, &catalogOffer{stamp, r.When, title, len(c.Projects), len(c.Templates)}
}
func (s *studio) offerCatalog() *catalogOffer {
	_, offer := s.readReplica()
	return offer
}
func (s *studio) restoreCatalog(id string) error {
	r, offer := s.readReplica()
	if offer == nil || offer.ID != id || s.v.CatalogRecovery == nil || s.v.CatalogRecovery.ID != id {
		return errors.New("配置副本已变化或无效，请重新打开工作台")
	}
	path := s.catalogPath()
	old, stamp, e := catalogBytes(path)
	if e != nil || stamp != s.catalogStamp {
		return errors.New("原清单发生变化，请重新打开工作台")
	}
	msg := "已从副本恢复项目清单，业务数据未变"
	if stamp != "absent" {
		keep, err := os.CreateTemp(filepath.Dir(path), "projects-damaged-*.json")
		if err != nil {
			return err
		}
		if _, err = keep.Write(old); err == nil {
			err = keep.Sync()
		}
		if err = errors.Join(err, keep.Close()); err != nil {
			return err
		}
		msg += "。原文件保存在 " + keep.Name()
	}
	if e = writeMetadata(path, r.Data); e != nil {
		return e
	}
	if e = s.loadCatalog(); e != nil {
		return e
	}
	s.configError = nil
	s.v.CatalogRecovery = nil
	s.v.Phase = "已停止"
	s.noteLocked(msg)
	return nil
}
