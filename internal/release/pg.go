package release

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runcask/internal/disk"
	"runcask/internal/jvm"
	"runtime"
	"sort"
)

const pgArchive = "pg17-windows.txz"

func pgSource() string { return filepath.Join(jvm.Portable(), pgArchive) }
func addPostgres(ctx context.Context, add func(string, string) error) error {
	t, e := os.MkdirTemp("", "p2a-pg-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(t)
	if e = extractPG(ctx, pgSource(), t); e != nil {
		return e
	}
	return pgFiles(ctx, t, add)
}

func pgFiles(ctx context.Context, dir string, add func(string, string) error) error {
	var names []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return errors.New("POSTGRES 非普通文件")
		}
		n, e := filepath.Rel(dir, p)
		if e != nil {
			return e
		}
		names = append(names, filepath.ToSlash(n))
		return ctx.Err()
	})
	if err != nil {
		return err
	}
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		p := filepath.Join(dir, n)
		sum, e := HashContext(ctx, p)
		if e != nil {
			return e
		}
		fmt.Fprintf(h, "%s %s\n", n, sum)
		if add != nil {
			if e = add(p, "deps/pg17/"+n); e != nil {
				return e
			}
		}
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != "f640858b47a9b1df79c81bbc6cf3abbef63fe73ff362b523057a3be78b8102f8" {
		return errors.New("POSTGRES 文件清单校验失败")
	}
	return nil
}

func unpackPostgres(ctx context.Context, out string) error {
	src := filepath.Join(out, "deps", "pg17")
	target := filepath.Join(out, "runtime", "pg17")
	if _, e := os.Lstat(src); os.IsNotExist(e) { // Legacy installers only
		if e = os.Mkdir(target, 0700); e != nil {
			return e
		}
		return extractPG(ctx, filepath.Join(out, "deps", pgArchive), target)
	}
	if e := pgFiles(ctx, src, nil); e != nil {
		return e
	}
	return disk.Rename(src, target)
}
const pgArchiveSHA = "2456fe3f7b6a43a265b9b7220c575d2e4ef862720025d3990214e4bd02c3e1d1"

// VerifyPGArchive verifies that path is a regular file matching the pinned pg17-windows.txz SHA-256.
func VerifyPGArchive(path string) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() == 0 {
		return errors.New("POSTGRES Windows 运行库不是有效的普通文件")
	}
	sum, err := HashContext(context.Background(), path)
	if err != nil || sum != pgArchiveSHA {
		return errors.New("POSTGRES Windows 运行库 SHA-256 校验失败（文件可能损坏或版本不符）")
	}
	return nil
}

func extractPG(ctx context.Context, src, target string) error {
	sum, e := HashContext(ctx, src)
	if e != nil || sum != pgArchiveSHA {
		return errors.New("POSTGRES Windows 运行库缺失或校验失败")
	}
	if e = disk.Check(target, "解开 PostgreSQL", 110<<20); e != nil {
		return e
	}

	tar := "/usr/bin/tar"
	if runtime.GOOS == "windows" {
		tar = filepath.Join(os.Getenv("SYSTEMROOT"), "System32", "tar.exe")
	}
	if e = exec.CommandContext(ctx, tar, "-xf", src, "-C", target).Run(); e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("POSTGRES 无法解压，请检查系统 tar 工具是否可用")
	}
	for _, n := range []string{"postgres", "initdb", "pg_ctl"} {
		if e = checkLauncher(filepath.Join(target, "bin", n+".exe")); e != nil {
			return e
		}
	}
	return nil
}
