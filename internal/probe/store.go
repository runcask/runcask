package probe

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"project2app/internal/build"
	"project2app/internal/disk"
	"project2app/internal/stream"
	"slices"
	"strings"
	"time"
)

var coldNames = []string{"data", "uploads", "upload-dir", "files", "storage", "state.bin"}

type state struct{ Master, App, Schema string }

func stamp() string { return time.Now().Format("20060102-150405.000000000") }
func locked(root string) (func(), error) {
	if e := os.MkdirAll(root, 0700); e != nil {
		return nil, e
	}
	return acquire(filepath.Join(root, "instance.lock"))
}
func readState(dir string) (state, error) {
	var s state
	if !realDir(dir) || !realDir(filepath.Join(dir, "data")) || !regularFile(filepath.Join(dir, "state.bin")) {
		return s, errors.New("缺少初始化标记或数据目录异常，已停止以保护旧数据")
	}
	b, e := os.ReadFile(filepath.Join(dir, "state.bin"))
	if e != nil {
		return s, errors.New("缺少初始化标记，已停止以保护旧数据")
	}
	raw, e := protect(b, false)
	if e != nil || json.Unmarshal(raw, &s) != nil || len(s.App) != 64 || len(s.Master) != 64 || s.Schema == "" {
		return s, errors.New("无法读取此用户的数据凭据")
	}
	if strings.HasPrefix(s.Schema, "postgresql-") {
		data := filepath.Join(dir, "data")
		if _, e := os.Lstat(filepath.Join(data, "postmaster.pid")); !os.IsNotExist(e) {
			return s, errors.New("POSTGRES 运行标记存在，拒绝读取活动库")
		}
		version, e := os.ReadFile(filepath.Join(data, "PG_VERSION"))
		if e != nil || strings.TrimSpace(string(version)) != "17" || !regularFile(filepath.Join(data, "global", "pg_control")) || !realDir(filepath.Join(data, "base")) {
			return s, errors.New("POSTGRES 数据目录不完整或版本不匹配")
		}
		return s, nil
	}
	for prefix, file := range map[string]string{"sqlite-": "embedded.sqlite", "h2-": "embedded.mv.db"} {
		if strings.HasPrefix(s.Schema, prefix) {
			if st, e := os.Lstat(filepath.Join(dir, "data", file)); e != nil || !st.Mode().IsRegular() {
				return s, errors.New("JDBC 数据文件缺失，已停止以保护已有数据")
			}
			return s, nil
		}
	}
	if s.Schema == schemaHash(noDB) {
		if f, e := os.Stat(filepath.Join(dir, "data")); e != nil || !f.IsDir() {
			return s, errors.New("数据目录不完整")
		}
		return s, nil
	}
	if f, e := os.Lstat(filepath.Join(dir, "data", "mysql.ibd")); e != nil || !f.Mode().IsRegular() {
		return s, errors.New("数据库不完整，不会重新初始化")
	}
	return s, nil
}
func saveState(dir string, s state) error {
	b, e := json.Marshal(s)
	if e != nil {
		return e
	}
	b, e = protect(b, true)
	if e != nil {
		return e
	}
	return os.WriteFile(filepath.Join(dir, "state.bin"), b, 0600)
}
func fingerprint(dir string) (string, error) {
	return fingerprintContext(context.Background(), dir, nil)
}
func fingerprintContext(ctx context.Context, dir string, stats *BackupCheck) (string, error) {
	return hashTree(ctx, dir, stats, false)
}
func hashTree(ctx context.Context, dir string, stats *BackupCheck, managedOnly bool) (string, error) {
	h := sha256.New()
	e := filepath.WalkDir(dir, func(p string, f fs.DirEntry, e error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if e == nil && managedOnly && filepath.Dir(p) == dir && !slices.Contains(coldNames, f.Name()) {
			if f.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if e != nil || f.IsDir() {
			return e
		}
		if !f.Type().IsRegular() {
			return errors.New("拒绝非常规文件")
		}
		rel, _ := filepath.Rel(dir, p)
		in, e := os.Open(p)
		if e != nil {
			return e
		}
		defer in.Close()
		hash := sha256.New()
		size, e := stream.Copy(ctx, hash, in)
		if e != nil {
			return e
		}
		if stats != nil {
			stats.Files++
			stats.Bytes += size
		}
		fmt.Fprintf(h, "%q %x\n", rel, hash.Sum(nil))
		return nil
	})
	return fmt.Sprintf("%x", h.Sum(nil)), e
}

// PostgreSQL rejects a cluster restored with default 0755 directory permissions.
// Create the whole tree privately and reject links even if a source changes mid-copy.
func copyCold(ctx context.Context, src, dst string) error {
	return copyItems(ctx, src, dst, coldNames, true)
}
func copyItems(ctx context.Context, src, dst string, names []string, managed bool) error {
	if err := os.MkdirAll(dst, 0700); err != nil {
		return err
	}
	for _, name := range names {
		root := filepath.Join(src, name)
		if _, err := os.Lstat(root); name != "data" && name != "state.bin" && os.IsNotExist(err) {
			continue
		}
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e := ctx.Err(); e != nil {
				return e
			}
			if managed && path == root && d.IsDir() == (name == "state.bin") {
				return errors.New("备份目录结构不正确")
			}
			rel, e := filepath.Rel(src, path)
			if e != nil || !filepath.IsLocal(rel) {
				return errors.New("备份路径异常")
			}
			to := filepath.Join(dst, rel)
			if d.IsDir() {
				return os.Mkdir(to, 0700)
			}
			if !d.Type().IsRegular() {
				return errors.New("拒绝备份链接或非常规文件")
			}
			before, e := d.Info()
			if e != nil {
				return e
			}
			in, e := os.Open(path)
			if e != nil {
				return e
			}
			defer in.Close()
			if st, e := in.Stat(); e != nil || !st.Mode().IsRegular() || !os.SameFile(before, st) {
				return errors.New("备份期间源文件发生变化")
			}
			out, e := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if e != nil {
				return e
			}
			_, e = stream.Copy(ctx, out, in)
			return errors.Join(e, out.Close())
		})
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}
func backups(root string) []string {
	var names []string
	if !realDir(filepath.Join(root, "backups")) {
		return nil
	}
	ds, _ := os.ReadDir(filepath.Join(root, "backups"))
	for _, d := range ds {
		if d.IsDir() && !strings.HasPrefix(d.Name(), ".") {
			names = append(names, d.Name())
		}
	}
	slices.Reverse(names)
	return names
}
func Backups(root string) []string { return backups(root) }
func backup(ctx context.Context, root string) (string, error) {
	current := filepath.Join(root, "current")
	if _, e := readState(current); e != nil {
		return "", e
	}
	if _, e := os.Lstat(filepath.Join(current, "db.pid")); !os.IsNotExist(e) {
		return "", errors.New("数据库可能仍在运行，拒绝冷备份")
	}
	if e := checkColdSpace(ctx, root, current, false); e != nil {
		return "", e
	}
	b := filepath.Join(root, "backups")
	if e := os.MkdirAll(b, 0700); e != nil {
		return "", e
	}
	if !realDir(b) {
		return "", errors.New("备份目录不能是链接")
	}
	temp, e := os.MkdirTemp(b, ".new-")
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(temp)
	data := filepath.Join(temp, "snapshot")
	if e = copyCold(ctx, current, data); e != nil {
		return "", e
	}
	sum, e := fingerprintContext(ctx, data, nil)
	if e != nil {
		return "", e
	}
	source, e := hashTree(ctx, current, nil, true)
	if e != nil {
		return "", e
	}
	if source != sum {
		return "", errors.New("备份与原数据不一致，已中止操作并保留原数据")
	}
	if _, e = os.Lstat(filepath.Join(current, "db.pid")); !os.IsNotExist(e) {
		return "", errors.New("备份期间出现数据库运行标记，已中止操作")
	}
	if e = os.WriteFile(filepath.Join(temp, "sha256"), []byte(sum), 0600); e != nil {
		return "", e
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	id := stamp()
	return id, disk.Rename(temp, filepath.Join(b, id))
}

// Only operate on a stopped instance. A restore or reset first snapshots the current data.
func Manage(root, action, id string) (string, error) {
	return manage(root, action, id, "")
}
func manage(root, action, id, bundle string) (string, error) {
	return ManageContext(context.Background(), root, action, id, bundle, nil)
}

// ManageContext honors cancellation until commit. The rename and any rollback must finish together.
func ManageContext(ctx context.Context, root, action, id, bundle string, commit func() error) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	unlock, e := locked(root)
	if e != nil {
		return "", e
	}
	defer unlock()
	if action == "backup" {
		return backup(ctx, root)
	}
	if action != "reset" && action != "restore" {
		return "", errors.New("未知操作")
	}
	current := filepath.Join(root, "current")
	if _, blocked := Interrupted(root); blocked {
		return "", interruptedError
	}
	tmp, e := os.MkdirTemp(root, ".switch-")
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(tmp)
	if action == "restore" {
		dir, sum, e := snapshot(root, id)
		if e != nil {
			return "", e
		}
		if e = checkColdSpace(ctx, root, dir, true); e != nil {
			return "", e
		}
		if e = copyCold(ctx, dir, tmp); e != nil {
			return "", e
		}
		actual, e := fingerprintContext(ctx, tmp, nil)
		if e != nil {
			return "", e
		}
		if actual != sum {
			return "", errors.New("备份摘要不符")
		}
		if _, e := checkState(ctx, root, tmp, bundle); e != nil {
			return "", e
		}
	}
	var saved string
	if _, e = os.Lstat(current); e == nil {
		saved, e = backup(ctx, root)
		if e != nil {
			return "", e
		}
	} else if !os.IsNotExist(e) || action == "reset" {
		return "", e
	}
	if err := ctx.Err(); err != nil {
		return saved, err
	}
	if commit != nil {
		if err := commit(); err != nil {
			return saved, err
		}
	}
	if saved != "" {
		if e = disk.Rename(current, filepath.Join(root, "previous-"+saved)); e != nil {
			return saved, e
		}
	}
	if action == "restore" {
		if e = disk.Rename(tmp, current); e != nil {
			if saved != "" {
				if er := disk.Rename(filepath.Join(root, "previous-"+saved), current); er != nil {
					return saved, errors.Join(e, er)
				}
			}
			return saved, e
		}
	}
	if saved != "" {
		os.RemoveAll(filepath.Join(root, "previous-"+saved))
	}
	return saved, nil
}

func Lock(root string) (func(), error) { return locked(root) }
func ValidateBundle(dir string) error  { return ValidateContext(context.Background(), dir) }
func ValidateContext(ctx context.Context, dir string) error {
	if e := build.VerifyContext(ctx, dir); e != nil {
		return e
	}
	p, e := build.ProjectAt(dir)
	if e != nil {
		return e
	}
	if e = build.ValidateServices(ctx, dir, p); e != nil {
		return e
	}
	_, e = seedText(dir)
	return e
}
func BeforeUpgrade(root, bundle string) error {
	s, e := seedText(bundle)
	if e != nil {
		return e
	}
	cur := filepath.Join(root, "current")
	if _, e = os.Lstat(cur); os.IsNotExist(e) {
		if _, blocked := Interrupted(root); blocked {
			return interruptedError
		}
		return nil
	}
	old, e := readState(cur)
	if e != nil {
		return e
	}
	if old.Schema != schemaHash(s) {
		if _, e = increments(bundle, old.Schema); e != nil {
			return e
		}
	}
	_, e = backup(context.Background(), root)
	return e
}
