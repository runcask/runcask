// Package update implements owner-signed update channels. Trust is configured locally.
package update

import (
	"archive/zip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runcask/internal/detect"
	"runcask/internal/disk"
	"runcask/internal/release"
	"runcask/internal/stream"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	MacID       = "runcask-mac-arm64"
	LegacyMacID = "project2app-mac-arm64"

	feedPrefix       = "Runcask feed v1\n"
	legacyFeedPrefix = "Project2App feed v1\n"
)
const Version = detect.ToolVersion
const limit = 4 << 30

func isMacID(id string) bool { return id == MacID || id == LegacyMacID }
func sameTargetID(entryID, expectedID string) bool {
	return entryID == expectedID || (isMacID(entryID) && isMacID(expectedID))
}

type Source struct {
	Feed, Key string
	Auto      bool
}
type Entry struct {
	ID, Version, File, SHA256 string
	Bytes                     int64
}
type Document struct {
	Entry     Entry
	Signature string
}

var versionPattern = regexp.MustCompile(`^[0-9]{1,4}(\.[0-9]{1,4}){1,3}$`)

func newer(next, current string) bool {
	if !versionPattern.MatchString(next) || !versionPattern.MatchString(current) {
		return false
	}
	parse := func(s string) []int {
		a := make([]int, 4)
		for i, v := range strings.Split(s, ".") {
			a[i], _ = strconv.Atoi(v)
		}
		return a
	}
	return slices.Compare(parse(next), parse(current)) > 0
}
func (s Source) Validate() error {
	raw, err := base64.StdEncoding.DecodeString(s.Key)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return errors.New("更新公钥格式错误，请向发布者核对")
	}
	if filepath.IsAbs(s.Feed) && !strings.HasPrefix(s.Feed, `\\`) {
		return nil
	}
	u, e := url.Parse(s.Feed)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.HasSuffix(u.Path, "/") || u.Path == "" {
		return errors.New("请使用本机绝对路径或不带凭据的 HTTPS 清单地址")
	}
	return nil
}
func (e Entry) payload() []byte {
	b, _ := json.Marshal(e)
	return append([]byte(feedPrefix), b...)
}
func (e Entry) legacyPayload() []byte {
	b, _ := json.Marshal(e)
	return append([]byte(legacyFeedPrefix), b...)
}
func (e Entry) verifySignature(key ed25519.PublicKey, sig []byte) bool {
	return ed25519.Verify(key, e.payload(), sig) || ed25519.Verify(key, e.legacyPayload(), sig)
}
func (e Entry) valid() bool {
	if !versionPattern.MatchString(e.Version) || e.ID == "" || e.Bytes <= 0 || e.Bytes > limit || !filepath.IsLocal(e.File) || strings.ContainsAny(e.File, "/\\:\x00?#") || strings.Contains(e.File, "..") {
		return false
	}
	h, err := hex.DecodeString(e.SHA256)
	if err != nil || len(h) != 32 {
		return false
	}
	if isMacID(e.ID) {
		return strings.HasSuffix(e.File, ".zip")
	}
	return strings.HasSuffix(e.File, ".exe")
}
func Identify(file string, mac bool) (id, version string, err error) {
	if !mac {
		p, e := release.PackageProduct(file)
		return p.ID, p.Version, e
	}
	z, e := zip.OpenReader(file)
	if e != nil {
		return "", "", e
	}
	defer z.Close()
	readVer := func(name string) (string, bool, error) {
		f, err := z.Open(name)
		if os.IsNotExist(err) {
			return "", false, nil
		}
		if err != nil {
			return "", false, err
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, 64))
		return strings.TrimSpace(string(b)), true, err
	}
	vNew, hasNew, eNew := readVer("Runcask/distribution.version")
	if eNew != nil {
		return "", "", eNew
	}
	vOld, hasOld, eOld := readVer("Project2App/distribution.version")
	if eOld != nil {
		return "", "", eOld
	}
	if hasNew && hasOld {
		return "", "", errors.New("Mac 分发包包含冲突的版本文件")
	}
	if hasNew {
		return MacID, vNew, nil
	}
	if hasOld {
		return LegacyMacID, vOld, nil
	}
	return "", "", errors.New("找不到 Mac 分发版本文件")
}
func Sign(file string, priv ed25519.PrivateKey) (Document, error) {
	return signContext(context.Background(), file, priv, false)
}

// SignLegacy signs a legacy Project2App-format archive using the legacy
// "Project2App feed v1\n" domain prefix so pre-rename Project2App clients
// can verify the feed. It refuses to legacy-sign Runcask-format archives
// that pre-rename clients cannot unpack.
func SignLegacy(file string, priv ed25519.PrivateKey) (Document, error) {
	return signContext(context.Background(), file, priv, true)
}

func isLegacyPackage(file string, mac bool) bool {
	z, err := zip.OpenReader(file)
	if err != nil {
		return false
	}
	defer z.Close()
	if mac {
		_, errOld := z.Open("Project2App/distribution.version")
		_, errNew := z.Open("Runcask/distribution.version")
		return errOld == nil && os.IsNotExist(errNew)
	}
	_, errOld := z.Open(release.LauncherLegacy)
	_, errNew := z.Open(release.LauncherCurrent)
	return errOld == nil && os.IsNotExist(errNew)
}

func signContext(ctx context.Context, file string, priv ed25519.PrivateKey, legacy bool) (Document, error) {
	var doc Document
	mac := strings.HasSuffix(file, ".zip")
	id, version, e := Identify(file, mac)
	if e != nil {
		return doc, e
	}
	if legacy && !isLegacyPackage(file, mac) {
		return doc, errors.New("旧版 Project2App 客户端无法解包新版 Runcask 安装包，请勿使用旧签名格式；改名前用户请直接运行新版安装包或解压新版 Mac 分发包完成一次性迁移")
	}
	st, e := os.Lstat(file)
	if e != nil || !st.Mode().IsRegular() {
		return doc, errors.New("更新包必须为普通文件")
	}
	hash, e := release.HashContext(ctx, file)
	if e != nil {
		return doc, e
	}
	doc.Entry = Entry{id, version, filepath.Base(file), hash, st.Size()}
	if !doc.Entry.valid() || len(priv) != ed25519.PrivateKeySize {
		return doc, errors.New("无效更新包，请使用稳定数字版本、有效签名密钥和不超过 4 GiB 的文件")
	}
	payload := doc.Entry.payload()
	if legacy {
		payload = doc.Entry.legacyPayload()
	}
	doc.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, payload))
	return doc, nil
}
func verify(s Source, doc Document, id, current string) error {
	if err := s.Validate(); err != nil {
		return err
	}
	key, _ := base64.StdEncoding.DecodeString(s.Key)
	sig, err := base64.StdEncoding.DecodeString(doc.Signature)
	if err != nil || !doc.Entry.valid() || !doc.Entry.verifySignature(key, sig) {
		return errors.New("更新签名无效，未安装")
	}
	if !sameTargetID(doc.Entry.ID, id) {
		return errors.New("更新项目标识不匹配")
	}
	if !versionPattern.MatchString(current) {
		return errors.New("自动更新仅支持稳定数字版本")
	}
	if !newer(doc.Entry.Version, current) {
		return ErrCurrent
	}
	return nil
}

var ErrCurrent = errors.New("没有更高版本")

func (s Source) open(ctx context.Context, name string) (io.ReadCloser, error) {
	if filepath.IsAbs(s.Feed) {
		path := s.Feed
		if name != "" {
			path = filepath.Join(filepath.Dir(path), name)
		}
		if st, e := os.Lstat(path); e != nil || !st.Mode().IsRegular() {
			return nil, errors.New("未找到更新文件或路径不是普通文件")
		}
		return os.Open(path)
	}
	u, _ := url.Parse(s.Feed)
	if name != "" {
		u = u.ResolveReference(&url.URL{Path: name})
	}
	client := http.Client{Timeout: 12 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" || r.URL.Host != u.Host || r.URL.User != nil || len(via) > 4 {
			return errors.New("不允许跨站更新跳转")
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("连接更新源失败，请检查 HTTPS 地址和网络")
	}
	if res.StatusCode != 200 {
		res.Body.Close()
		return nil, fmt.Errorf("更新源返回 HTTP %d", res.StatusCode)
	}
	return res.Body, nil
}
func Fetch(ctx context.Context, s Source, id, current, folder string) (Document, error) {
	return FetchProgress(ctx, s, id, current, folder, nil)
}

type progressWriter struct {
	done, total int64
	report      func(int64, int64)
}

func (w *progressWriter) Write(b []byte) (int, error) {
	w.done += int64(len(b))
	if w.report != nil {
		w.report(min(w.done, w.total), w.total)
	}
	return len(b), nil
}

func readOffer(ctx context.Context, s Source, id, current string) (Document, error) {
	var doc Document
	if e := ctx.Err(); e != nil {
		return doc, e
	}
	if e := s.Validate(); e != nil {
		return doc, e
	}
	f, e := s.open(ctx, "")
	if e != nil {
		return doc, e
	}
	raw, e := io.ReadAll(io.LimitReader(f, 65537))
	f.Close()
	if e != nil || len(raw) > 65536 || json.Unmarshal(raw, &doc) != nil {
		return doc, errors.New("无法读取更新清单")
	}
	if e = verify(s, doc, id, current); e != nil {
		return doc, e
	}

	return doc, nil
}
func confirmOffer(ctx context.Context, s Source, d Document, id, current string) error {
	check, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	offered, e := readOffer(check, s, id, current)
	if e != nil {
		return fmt.Errorf("安装前无法确认更新清单，保留原版本。%w", e)
	}
	if offered != d {
		return errors.New("发布清单已改变，请重新检查更新")
	}
	return check.Err()
}

// Always check the signed feed, even when the file is already cached.
func FetchProgress(ctx context.Context, s Source, id, current, folder string, report func(int64, int64)) (Document, error) {
	doc, e := readOffer(ctx, s, id, current)
	if e != nil {
		return doc, e
	}
	entry := doc.Entry
	if e = os.MkdirAll(folder, 0700); e != nil {
		return doc, e
	}
	target := Package(folder, doc)
	previous, statErr := os.Lstat(target)
	if statErr == nil {
		if !previous.Mode().IsRegular() {
			return doc, errors.New("更新缓存路径不是普通文件")
		}
		if Recheck(ctx, s, doc, id, current, folder) == nil {
			return doc, ctx.Err()
		}
	} else if !os.IsNotExist(statErr) {
		return doc, statErr
	}
	if e = ctx.Err(); e != nil {
		return doc, e
	}
	if e = disk.Check(folder, "下载更新", entry.Bytes); e != nil {
		return doc, e
	}
	if report != nil {
		report(0, entry.Bytes)
	}
	in, e := s.open(ctx, entry.File)
	if e != nil {
		return doc, e
	}
	defer in.Close()
	dst, e := os.CreateTemp(folder, ".download-")
	if e != nil {
		return doc, e
	}
	defer os.Remove(dst.Name())
	h := sha256.New()
	n, e := stream.Copy(ctx, io.MultiWriter(dst, h, &progressWriter{total: entry.Bytes, report: report}), io.LimitReader(in, entry.Bytes+1))
	e = errors.Join(e, dst.Close())
	if e != nil {
		return doc, e
	}
	if n != entry.Bytes || hex.EncodeToString(h.Sum(nil)) != entry.SHA256 {
		return doc, errors.New("更新包大小或摘要不符")
	}
	if e = match(dst.Name(), entry); e != nil {
		return doc, e
	}
	if e = ctx.Err(); e != nil {
		return doc, e
	}
	if previous != nil {
		// Replace only the same corrupt cache file, after fully checking its replacement.
		if st, err := os.Lstat(target); err == nil && os.SameFile(st, previous) {
			return doc, disk.Rename(dst.Name(), target)
		}
	}
	if e = os.Link(dst.Name(), target); e != nil {
		if !os.IsExist(e) {
			return doc, e
		}
		if err := Recheck(ctx, s, doc, id, current, folder); err != nil {
			return doc, err
		}
	}
	return doc, nil
}
func Package(folder string, doc Document) string {
	return filepath.Join(folder, doc.Entry.SHA256+filepath.Ext(doc.Entry.File))
}
func match(file string, e Entry) error {
	id, v, err := Identify(file, isMacID(e.ID))
	if err != nil || id != e.ID || v != e.Version {
		return errors.New("更新文件内部标识或版本不匹配")
	}
	return nil
}
func Recheck(ctx context.Context, s Source, d Document, id, current, folder string) error {
	if e := verify(s, d, id, current); e != nil {
		return e
	}
	p := Package(folder, d)
	st, e := os.Lstat(p)
	if e != nil || !st.Mode().IsRegular() || st.Size() != d.Entry.Bytes {
		return errors.New("已下载的更新包丢失或大小发生变化")
	}
	h, e := release.HashContext(ctx, p)
	if e != nil || h != d.Entry.SHA256 {
		return errors.New("更新文件已变化，拒绝安装")
	}
	return match(p, d.Entry)
}
