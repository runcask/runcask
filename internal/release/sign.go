package release

import (
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runcask/internal/disk"
	"time"
)

// Secrets are only referenced by filename, never copied into a profile or command log.
type signer struct{ tool, pfx, pass, ca, tsa string }

func loadSigner() (signer, error) {
	tool, e := exec.LookPath("osslsigncode")
	s := signer{tool, os.Getenv("P2A_SIGN_PFX"), os.Getenv("P2A_SIGN_PASSFILE"), os.Getenv("P2A_SIGN_CA"), os.Getenv("P2A_SIGN_TSA")}
	if e != nil {
		return s, errors.New("SIGN 未找到 osslsigncode")
	}
	for _, path := range []string{s.pfx, s.pass} {
		st, e := os.Lstat(path)
		if e != nil || !filepath.IsAbs(path) || disk.CheckPrivateFile(path) != nil || st.Size() == 0 {
			return s, errors.New("SIGN 请配置 PFX 和口令文件的绝对路径并限制为仅本用户可读")
		}
	}
	if s.ca != "" && !filepath.IsAbs(s.ca) {
		return s, errors.New("SIGN CA 文件需要绝对路径")
	}
	if s.tsa != "" {
		u, e := url.Parse(s.tsa)
		if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
			return s, errors.New("SIGN 时间戳地址需要 HTTPS")
		}
	}
	return s, nil
}
func SigningReady() bool { _, e := loadSigner(); return e == nil }
func (s signer) apply(ctx context.Context, input, out string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	args := []string{"sign", "-pkcs12", s.pfx, "-readpass", s.pass, "-h", "sha256"}
	if s.tsa != "" {
		args = append(args, "-ts", s.tsa)
	}
	args = append(args, "-in", input, "-out", out)
	if err := exec.CommandContext(ctx, s.tool, args...).Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("SIGN 签名失败，请检查证书、口令和时间戳服务。未发布安装包")
	}
	args = []string{"verify"}
	if s.ca != "" {
		args = append(args, "-CAfile", s.ca)
	}
	args = append(args, "-in", out)
	if err := exec.CommandContext(ctx, s.tool, args...).Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("SIGN 签名校验失败，请检查证书链。未发布安装包")
	}
	return nil
}
