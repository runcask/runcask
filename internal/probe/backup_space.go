package probe

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"project2app/internal/disk"
)

func coldBytes(ctx context.Context, dir string) (int64, error) {
	if !realDir(dir) {
		return 0, errors.New("数据目录缺失或不是常规目录")
	}
	var total int64
	for _, name := range coldNames {
		path := filepath.Join(dir, name)
		if _, err := os.Lstat(path); name != "data" && name != "state.bin" && os.IsNotExist(err) {
			continue
		}
		err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e := ctx.Err(); e != nil {
				return e
			}
			if p == path && d.IsDir() == (name == "state.bin") {
				return errors.New("数据目录格式错误")
			}
			if d.IsDir() {
				return nil
			}
			if !d.Type().IsRegular() {
				return errors.New("备份目录内含链接或非常规文件")
			}
			st, err := d.Info()
			if err != nil {
				return err
			}
			if st.Size() < 0 || st.Size() > math.MaxInt64-total {
				return errors.New("备份大小异常")
			}
			total += st.Size()
			return nil
		})
		if err != nil {
			return 0, err
		}
	}
	return total, nil
}
func restoreBytes(ctx context.Context, root string, bytes int64) (int64, error) {
	current := filepath.Join(root, "current")
	if _, e := os.Lstat(current); os.IsNotExist(e) {
		return bytes, nil
	}
	rollback, err := coldBytes(ctx, current)
	if err != nil {
		return 0, err
	}
	if bytes < 0 || bytes > math.MaxInt64-rollback {
		return 0, errors.New("恢复大小异常")
	}
	return rollback + bytes, nil
}
func checkColdSpace(ctx context.Context, root, src string, restore bool) error {
	size, err := coldBytes(ctx, src)
	if err != nil {
		return err
	}
	action := "创建备份"
	if restore {
		size, err = restoreBytes(ctx, root, size)
		if err != nil {
			return err
		}
		action = "恢复数据并保留当前备份"
	}
	return disk.Check(root, action, size)
}
