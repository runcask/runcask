package probe

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"project2app/internal/stream"
	"strings"
)

// ZIP length for mysqlLiteSHA. No recompression is performed.
const SlimMySQLBytes int64 = 85945870

// Preserve the original compressed bytes, DLLs, plugins, messages and notices.
func SlimMySQL(src string, out io.Writer) error {
	return SlimContext(context.Background(), src, out)
}
func SlimContext(ctx context.Context, src string, out io.Writer) error {
	f, e := os.Open(src)
	if e != nil {
		return e
	}
	defer f.Close()
	c := win64[1]
	h := sha256.New()
	size, e := stream.Copy(ctx, h, f)
	if e != nil {
		return e
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != c.sha {
		return fmt.Errorf("SHA256 %s 文件不匹配", c.name)
	}
	z, e := zip.NewReader(f, size)
	if e != nil {
		return e
	}
	w := zip.NewWriter(out)
	for _, entry := range z.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !keepMySQL(entry) {
			continue
		}
		if e = w.Copy(entry); e != nil {
			return e
		}
	}
	return w.Close()
}

func keepMySQL(entry *zip.File) bool {
	n := strings.ToLower(strings.TrimPrefix(entry.Name, win64[1].prefix))
	if entry.FileInfo().IsDir() || strings.HasSuffix(n, ".pdb") || strings.HasSuffix(n, ".lib") || strings.HasPrefix(n, "include/") {
		return false
	}
	return !strings.HasPrefix(n, "bin/") || !strings.HasSuffix(n, ".exe") || n == "bin/mysql.exe" || n == "bin/mysqld.exe"
}
func ExpandedBytes(src string, slim bool) (int64, error) {
	z, e := zip.OpenReader(src)
	if e != nil {
		return 0, e
	}
	defer z.Close()
	var total int64
	for _, f := range z.File {
		if f.FileInfo().IsDir() || strings.HasSuffix(f.Name, ".pdb") || strings.HasSuffix(f.Name, ".lib") || slim && !keepMySQL(f) {
			continue
		}
		if f.UncompressedSize64 > 1<<40 || total > 1<<45 {
			return 0, fmt.Errorf("运行库大小异常")
		}
		total += int64(f.UncompressedSize64)
	}
	return total, nil
}
