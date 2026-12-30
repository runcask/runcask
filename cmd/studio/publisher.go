package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runcask/internal/update"
	"runtime"
	"sort"
	"strings"
)

type publication struct {
	File, Version, Public, Feed string
}

type knownManifest struct {
	Output    string `json:"output"`
	Name      string `json:"name"`
	ProjectID string `json:"projectId"`
	File      string `json:"file,omitempty"`
}

type publicationStatus struct {
	Pub             *publication
	Protected       map[string]bool
	ProtectedFolded map[string]bool
	ProtectedInfos  []os.FileInfo
	State           string
	Err             error
}

func knownManifestsPath(home string) string {
	return filepath.Join(home, "studio", "known-manifests.json")
}

func knownManifestKey(output, name string) string {
	n := name
	if caseInsensitiveOS() {
		n = foldFilename(n)
	}
	return filepath.Clean(output) + "\x00" + n
}

func loadKnownManifests(home string) (map[string]knownManifest, error) {
	out := map[string]knownManifest{}
	if home == "" {
		return out, nil
	}
	path := knownManifestsPath(home)
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return out, nil
	}
	if err != nil {
		return out, errors.New("无法检查更新清单登记文件 known-manifests.json，为防止误清理已发布安装包已暂停清理")
	}
	if !st.Mode().IsRegular() || st.Size() > 256<<10 {
		return out, errors.New("更新清单登记文件 known-manifests.json 异常或过大，为防止误清理已发布安装包已暂停清理")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return out, errors.New("无法读取更新清单登记文件 known-manifests.json，为防止误清理已发布安装包已暂停清理")
	}
	var parsed map[string]knownManifest
	if json.Unmarshal(b, &parsed) != nil || parsed == nil {
		return out, errors.New("更新清单登记文件 known-manifests.json 内容损坏（例如为 null 或格式无效），已保留原文件并暂停清理")
	}
	return parsed, nil
}

func saveKnownManifests(home string, m map[string]knownManifest) {
	if home == "" {
		return
	}
	path := knownManifestsPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return
	}
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	_ = writeMetadata(path, append(b, '\n'))
}

func parseFeedOwnership(raw []byte) (parsedID, parsedFile string, validJSON, hasFeedKeys bool) {
	var top map[string]json.RawMessage
	if json.Unmarshal(raw, &top) != nil || top == nil {
		return "", "", false, false
	}
	validJSON = true
	for k, v := range top {
		if strings.EqualFold(k, "signature") {
			hasFeedKeys = true
		}
		if strings.EqualFold(k, "entry") {
			hasFeedKeys = true
			var inner map[string]json.RawMessage
			if json.Unmarshal(v, &inner) == nil {
				for ik, iv := range inner {
					if strings.EqualFold(ik, "id") {
						var got string
						if json.Unmarshal(iv, &got) == nil {
							parsedID = got
						}
					} else if strings.EqualFold(ik, "file") {
						var got string
						if json.Unmarshal(iv, &got) == nil {
							parsedFile = got
						}
					}
				}
			}
		}
	}
	return parsedID, parsedFile, validJSON, hasFeedKeys
}

func looksLikeProjectFeed(raw []byte, name, id string) bool {
	if id == "" {
		return false
	}
	parsedID, _, validJSON, _ := parseFeedOwnership(raw)
	if validJSON {
		return strings.EqualFold(parsedID, id)
	}
	// Truncated or syntactically corrupted JSON: treat as a project manifest if it
	// references this project ID alongside feed-like fields or filename.
	lower := strings.ToLower(string(raw))
	quotedID := `"` + strings.ToLower(id) + `"`
	if strings.Contains(lower, quotedID) {
		if strings.Contains(lower, `"entry"`) || strings.Contains(lower, `"signature"`) ||
			strings.Contains(lower, `"sha256"`) || strings.Contains(lower, `"file"`) ||
			strings.Contains(strings.ToLower(name), strings.ToLower(id)) {
			return true
		}
	}
	return false
}

func foldFilename(name string) string {
	return strings.ToLower(name)
}

func caseInsensitiveOS() bool {
	return runtime.GOOS == "darwin" || runtime.GOOS == "windows"
}

func (ps publicationStatus) protects(dir, name string) bool {
	if name == "" {
		return false
	}
	if ps.Pub != nil && ps.Pub.File != "" {
		if ps.Pub.File == name || (caseInsensitiveOS() && strings.EqualFold(ps.Pub.File, name)) {
			return true
		}
	}
	if ps.Protected[name] {
		return true
	}
	if caseInsensitiveOS() && ps.ProtectedFolded[foldFilename(name)] {
		return true
	}
	if dir != "" && len(ps.ProtectedInfos) > 0 {
		if st, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			for _, ref := range ps.ProtectedInfos {
				if os.SameFile(st, ref) {
					return true
				}
			}
		}
	}
	return false
}

func pubStatusFromPub(pub *publication) publicationStatus {
	if pub == nil || pub.File == "" {
		return publicationStatus{State: "none"}
	}
	return publicationStatus{
		Pub:             pub,
		Protected:       map[string]bool{pub.File: true},
		ProtectedFolded: map[string]bool{foldFilename(pub.File): true},
		State:           "cached:" + pub.File + ":" + pub.Version,
	}
}

func (s *studio) publisherPaths(id string) (string, string) {
	return filepath.Join(s.home, "studio", "publisher-keys", id+".key"), filepath.Join(s.output, "update-"+id+".json")
}

func inspectPublication(home, output, id string) publicationStatus {
	if id == "" || output == "" {
		return publicationStatus{State: "none"}
	}
	cleanOut := filepath.Clean(output)
	key := filepath.Join(home, "studio", "publisher-keys", id+".key")
	primaryName := "update-" + id + ".json"
	primaryFeed := filepath.Join(output, primaryName)
	known, knownErr := loadKnownManifests(home)
	knownDirty := false
	recordKnown := func(name, projID, file string) {
		if home == "" || projID == "" || knownErr != nil {
			return
		}
		k := knownManifestKey(cleanOut, name)
		next := knownManifest{Output: cleanOut, Name: name, ProjectID: projID, File: file}
		if prev, ok := known[k]; ok {
			if next.File == "" {
				next.File = prev.File
			}
			if prev == next {
				return
			}
		}
		known[k] = next
		knownDirty = true
	}

	h := sha256.New()
	h.Write([]byte(id + "\x00"))
	if kst, err := os.Lstat(key); err == nil {
		h.Write([]byte("key:"))
		writeStatMeta(h, kst)
	} else {
		h.Write([]byte("key:absent\n"))
	}
	protected := map[string]bool{}
	protectedFolded := map[string]bool{}
	var protectedInfos []os.FileInfo
	var status publicationStatus
	if knownErr != nil {
		h.Write([]byte("known:corrupt\n"))
		status.Err = knownErr
	}

	protectFile := func(file string) {
		if file == "" {
			return
		}
		protected[file] = true
		protectedFolded[foldFilename(file)] = true
		if refInfo, err := os.Lstat(filepath.Join(output, file)); err == nil {
			protectedInfos = append(protectedInfos, refInfo)
		}
	}

	checkFile := func(path, name string, primary bool) {
		rec, hasRec := known[knownManifestKey(cleanOut, name)]
		knownForThis := primary || (hasRec && strings.EqualFold(rec.ProjectID, id))
		knownForOther := !primary && hasRec && rec.ProjectID != "" && !strings.EqualFold(rec.ProjectID, id)
		protectRemembered := func() {
			if knownForThis && rec.File != "" {
				protectFile(rec.File)
			}
		}

		st, err := os.Lstat(path)
		if primary && os.IsNotExist(err) {
			h.Write([]byte("primary:absent\n"))
			return
		}
		if err != nil {
			if !knownForOther {
				protectRemembered()
				fmt.Fprintf(h, "err:%s:%v\n", name, err)
				if status.Err == nil {
					status.Err = fmt.Errorf("无法读取更新清单 %s，为防止误清理已发布安装包已暂停清理", name)
				}
			}
			return
		}
		if !st.Mode().IsRegular() {
			if !knownForOther {
				protectRemembered()
				fmt.Fprintf(h, "bad:%s:%s\n", name, st.Mode().String())
				if status.Err == nil {
					status.Err = fmt.Errorf("更新清单 %s 文件类型异常，为防止误清理已发布安装包已暂停清理", name)
				}
			}
			return
		}
		if st.Size() > 65536 {
			if !knownForOther {
				protectRemembered()
				fmt.Fprintf(h, "oversize:%s:%d\n", name, st.Size())
				if status.Err == nil {
					status.Err = fmt.Errorf("更新清单 %s 超过 64 KiB 限制，为防止误清理已发布安装包已暂停清理", name)
				}
			}
			return
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			if !knownForOther {
				protectRemembered()
				fmt.Fprintf(h, "readerr:%s:%v\n", name, err)
				if status.Err == nil {
					status.Err = fmt.Errorf("无法读取更新清单 %s（请检查文件权限），为防止误清理已发布安装包已暂停清理", name)
				}
			}
			return
		}

		parsedID, parsedFile, validJSON, hasFeedKeys := parseFeedOwnership(raw)
		if !validJSON {
			// Truncated or syntactically broken JSON (including truncated to just "{" or empty):
			// fail closed unless this file was previously identified strictly as another project's feed.
			if knownForThis || !knownForOther || looksLikeProjectFeed(raw, name, id) {
				protectRemembered()
				rawSum := sha256.Sum256(raw)
				fmt.Fprintf(h, "corrupt:%s:%x\n", name, rawSum)
				if status.Err == nil {
					status.Err = fmt.Errorf("更新清单 %s 内容损坏或被截断，为防止误清理已发布安装包已暂停清理", name)
				}
			}
			return
		}
		if !primary {
			if parsedID != "" && !strings.EqualFold(parsedID, id) {
				if !knownForThis {
					recordKnown(name, parsedID, parsedFile)
					return
				}
				// Previously owned by this project and modified to another ID -> fall through to block.
			} else if parsedID == "" && !knownForThis && !hasFeedKeys && !looksLikeProjectFeed(raw, name, id) {
				// Valid unrelated JSON object without feed fields and never associated with this project.
				return
			}
		}

		if primary || strings.EqualFold(parsedID, id) {
			recordKnown(name, id, parsedFile)
		}
		rawSum := sha256.Sum256(raw)
		d, pubKey, vErr := update.PublishedRelease(key, path, id)
		if vErr != nil {
			protectRemembered()
			protectFile(parsedFile)
			fmt.Fprintf(h, "unverified:%s:%x\n", name, rawSum)
			if status.Err == nil {
				status.Err = fmt.Errorf("更新清单 %s 无法验证（%v），为防止误清理已发布安装包已暂停清理", name, vErr)
			}
			return
		}
		recordKnown(name, id, d.Entry.File)
		fmt.Fprintf(h, "valid:%s:%x:%s:%s\n", name, rawSum, d.Entry.File, d.Entry.Version)
		protectFile(d.Entry.File)
		if primary || status.Pub == nil {
			status.Pub = &publication{d.Entry.File, d.Entry.Version, pubKey, name}
		}
	}

	checkFile(primaryFeed, primaryName, true)
	if entries, err := os.ReadDir(output); err == nil {
		var others []string
		for _, entry := range entries {
			name := entry.Name()
			if !strings.EqualFold(name, primaryName) && strings.EqualFold(filepath.Ext(name), ".json") {
				others = append(others, name)
			}
		}
		sort.Strings(others)
		for _, name := range others {
			checkFile(filepath.Join(output, name), name, false)
		}
	}
	if knownDirty {
		saveKnownManifests(home, known)
	}

	status.Protected = protected
	status.ProtectedFolded = protectedFolded
	status.ProtectedInfos = protectedInfos
	status.State = hex.EncodeToString(h.Sum(nil))[:32]
	return status
}

func (s *studio) applyPublicationLocked(st publicationStatus) {
	s.pubStatus = st
	s.v.Publication = st.Pub
	if st.Err != nil {
		s.v.PublicationError = st.Err.Error()
	} else {
		s.v.PublicationError = ""
	}
}

func (s *studio) loadPublication() publicationStatus {
	st := inspectPublication(s.home, s.output, s.v.Book.Active)
	s.applyPublicationLocked(st)
	return st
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
	_, _, err = update.PublishFeed(ctx, key, src, feed, id, item.Digest)
	if err != nil {
		return err
	}
	s.Lock()
	defer s.Unlock()
	s.loadPublication()
	s.v.Orphans = s.scanOrphans()
	s.noteLocked("本地更新清单已生成，请单独保存发布密钥。尚未上传任何文件")
	return nil
}
