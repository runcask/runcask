package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runcask/internal/disk"
)

func CreatePublisherKey(path string) (string, error) {
	pub, priv, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		return "", e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".private-")
	if e != nil {
		return "", e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(priv.Seed())
	if e = errors.Join(e, f.Sync(), f.Close()); e != nil {
		return "", e
	}
	if e = disk.LockdownPrivateFile(f.Name()); e != nil {
		return "", e
	}
	if e = os.Link(f.Name(), path); e != nil {
		return "", e
	}
	return base64.StdEncoding.EncodeToString(pub), nil
}
func readPublisherKey(path string) (ed25519.PrivateKey, string, error) {
	st, e := os.Lstat(path)
	if e != nil || disk.CheckPrivateFile(path) != nil || st.Size() != ed25519.SeedSize {
		return nil, "", errors.New("请检查项目发布密钥与文件权限")
	}
	seed, e := os.ReadFile(path)
	if e != nil || len(seed) != ed25519.SeedSize {
		return nil, "", errors.New("无法读取项目发布密钥")
	}
	priv := ed25519.NewKeyFromSeed(seed)
	return priv, base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey)), nil
}
func SignedFeed(path, key, id string) (Document, error) {
	var d Document
	st, e := os.Lstat(path)
	if e != nil {
		return d, e
	}
	if !st.Mode().IsRegular() || st.Size() > 65536 {
		return d, errors.New("目标清单异常，未覆盖")
	}
	b, e := os.ReadFile(path)
	if e != nil || json.Unmarshal(b, &d) != nil {
		return d, errors.New("已有文件不是有效更新清单，未覆盖")
	}
	e = verify(Source{Feed: path, Key: key}, d, id, "0.0")
	if e == ErrCurrent {
		e = nil
	}
	return d, e
}
func PublishedRelease(keyFile, path, id string) (Document, string, error) {
	_, pub, e := readPublisherKey(keyFile)
	if e != nil {
		return Document{}, "", e
	}
	d, e := SignedFeed(path, pub, id)
	return d, pub, e
}

// expectedID and digest bind a desktop release to the export the user confirmed.
func PublishFeed(ctx context.Context, keyFile, src, dst, expectedID, digest string) (Document, string, error) {
	return publishFeed(ctx, keyFile, src, dst, expectedID, digest, false)
}

// PublishFeedLegacy publishes a legacy-format Project2App package using the legacy
// "Project2App feed v1\n" signature prefix for pre-rename clients.
func PublishFeedLegacy(ctx context.Context, keyFile, src, dst, expectedID, digest string) (Document, string, error) {
	return publishFeed(ctx, keyFile, src, dst, expectedID, digest, true)
}

func publishFeed(ctx context.Context, keyFile, src, dst, expectedID, digest string, legacy bool) (Document, string, error) {
	var empty Document
	if !filepath.IsAbs(dst) || !filepath.IsAbs(src) || filepath.Dir(src) != filepath.Dir(dst) || filepath.Ext(dst) != ".json" || filepath.Clean(dst) == filepath.Clean(keyFile) {
		return empty, "", errors.New("请指定同一目录的安装包和 .json 清单")
	}
	priv, pub, e := readPublisherKey(keyFile)
	if e != nil {
		return empty, "", e
	}
	d, e := signContext(ctx, src, priv, legacy)
	if e != nil {
		return empty, "", e
	}
	if expectedID != "" && (d.Entry.ID != expectedID || d.Entry.SHA256 != digest) {
		return empty, "", errors.New("更新包与本项目导出记录不符")
	}
	if e = ctx.Err(); e != nil {
		return empty, "", e
	}
	// Serialize writers with a crash-safe OS lock during the short compare-and-replace phase.
	lockPath := filepath.Join(filepath.Dir(dst), "."+filepath.Base(dst)+".lock")
	unlock, e := disk.Lock(lockPath)
	if e != nil {
		return empty, "", errors.New("无法锁定更新清单，请检查权限及是否有其他发布任务")
	}
	defer unlock()
	prev, e := SignedFeed(dst, pub, d.Entry.ID)
	absent := os.IsNotExist(e)
	if !absent {
		if e != nil {
			return empty, "", errors.New("原清单无效，或项目和发布密钥不匹配，未覆盖")
		}
		if prev == d {
			return prev, pub, nil
		}
		sameEntry := prev.Entry == d.Entry && sameTargetID(prev.Entry.ID, d.Entry.ID)
		if !sameEntry && !newer(d.Entry.Version, prev.Entry.Version) {
			return empty, "", errors.New("版本号必须高于已发布的 " + prev.Entry.Version + "，请提高版本后重新导出")
		}
	}
	f, e := os.CreateTemp(filepath.Dir(dst), ".channel-")
	if e != nil {
		return empty, "", e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(d)
	if e = errors.Join(e, f.Sync(), f.Close(), ctx.Err()); e != nil {
		return empty, "", e
	}
	if absent {
		e = os.Link(f.Name(), dst)
	} else {
		e = disk.Rename(f.Name(), dst)
	}
	if e != nil {
		return empty, "", e
	}
	return d, pub, nil
}
