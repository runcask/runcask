package runtimefetch

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runcask/internal/stream"
	"runtime"
	"strings"
)

// Both platforms use a single .txz member inside a verified Maven artifact.
func extractPostgresPayload(ctx context.Context, jarPath, dest string) error {
	z, err := zip.OpenReader(jarPath)
	if err != nil {
		return err
	}
	defer z.Close()
	var payload *zip.File
	for _, f := range z.File {
		if f.Mode().IsRegular() && strings.HasSuffix(strings.ToLower(f.Name), ".txz") {
			if payload != nil {
				return errors.New("PostgreSQL 归档含多个 .txz 文件")
			}
			payload = f
		}
	}
	if payload == nil {
		return errors.New("PostgreSQL 归档中未找到 .txz 文件")
	}
	src, err := payload.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = stream.Copy(ctx, out, src)
	return errors.Join(err, out.Sync(), out.Close())
}

func macPostgresSpec() artifactSpec {
	if runtime.GOARCH == "arm64" {
		return pgMacARMSpec
	}
	return pgMacIntelSpec
}

func verifyMacPostgres(ctx context.Context, dir string) error {
	required := []string{"bin/postgres", "bin/initdb", "bin/pg_ctl", "share/postgresql/postgres.bki"}
	// Existing shell installations carry a SHA marker but no file manifest.
	// For new installs verifyUnpackedDir also checks every recorded file.
	if err := verifyUnpackedDir(ctx, dir, macPostgresSpec().SHA256, required, false); err != nil {
		return err
	}
	for _, name := range required[:3] {
		if st, err := os.Lstat(filepath.Join(dir, name)); err != nil || st.Mode()&0111 == 0 {
			return fmt.Errorf("PostgreSQL 运行库缺少执行权限：%s", name)
		}
	}
	return nil
}

func ensureMacPostgres(ctx context.Context, portableDir string, opts Options) error {
	target := filepath.Join(portableDir, "pg17")
	err := verifyMacPostgres(ctx, target)
	if err == nil {
		opts.log("已就绪 " + target)
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	corrupt := !errors.Is(err, ErrNotInstalled)
	if corrupt && !opts.BackupCorrupt {
		return fmt.Errorf("已有异常目录，请保留并检查 %s（%w）", target, err)
	}
	stage, err := os.MkdirTemp(portableDir, ".pg17-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	spec := macPostgresSpec()
	opts.log("正在下载并校验 PostgreSQL 17 macOS 运行库")
	jar, err := downloadVerified(ctx, stage, spec, opts.log)
	if err != nil {
		return err
	}
	txz := filepath.Join(stage, "pg17.txz")
	if err := extractPostgresPayload(ctx, jar, txz); err != nil {
		return err
	}
	next := filepath.Join(stage, "pg17")
	if err := os.Mkdir(next, 0700); err != nil {
		return err
	}
	if err := exec.CommandContext(ctx, "/usr/bin/tar", "-xJf", txz, "-C", next).Run(); err != nil {
		return fmt.Errorf("解压本机 PostgreSQL 17 失败：%w", err)
	}
	entries, err := collectDirManifest(ctx, next)
	if err != nil {
		return err
	}
	if err := writeDirVerification(next, spec.SHA256, entries); err != nil {
		return err
	}
	if err := verifyMacPostgres(ctx, next); err != nil {
		return err
	}
	if err := exec.CommandContext(ctx, filepath.Join(next, "bin", "postgres"), "--version").Run(); err != nil {
		return fmt.Errorf("无法运行本机 PostgreSQL 17：%w", err)
	}
	return publishPrepared(ctx, next, target, corrupt, opts)
}
