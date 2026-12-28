package probe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"project2app/internal/disk"
	"strings"
	"time"
)

var interruptedError = errors.New("发现未完成的数据切换，请先到「数据与备份」找回原数据")

// A stopped reset or restore can leave the original directory between its two renames.
// Only an unambiguous, timestamped candidate is eligible for automatic inspection.
func Interrupted(root string) (string, bool) {
	if _, e := os.Lstat(filepath.Join(root, "current")); !os.IsNotExist(e) {
		return "", false
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", !os.IsNotExist(err)
	}
	id := ""
	for _, entry := range entries {
		name, ok := strings.CutPrefix(entry.Name(), "previous-")
		if !ok {
			continue
		}
		ts, e := time.Parse("20060102-150405.000000000", name)
		if id != "" || !entry.IsDir() || e != nil || ts.Format("20060102-150405.000000000") != name {
			return "", true
		}
		id = name
	}
	return id, id != ""
}

// Reinstate the original, including non-managed files. Never delete or select between candidates.
func RecoverInterrupted(root, id string) error {
	unlock, e := locked(root)
	if e != nil {
		return e
	}
	defer unlock()
	chosen, blocked := Interrupted(root)
	if !blocked || id == "" || id != chosen {
		return errors.New("原数据目录已变化或无法唯一识别，请检查数据目录")
	}
	dir := filepath.Join(root, "previous-"+id)
	if _, err := os.Lstat(filepath.Join(dir, "db.pid")); !os.IsNotExist(err) {
		return errors.New("数据库可能仍在运行，请先确认已经关闭")
	}
	if _, err := readState(dir); err != nil {
		return err
	}
	_, want, err := snapshot(root, id)
	if err != nil {
		return err
	}
	actual, err := hashTree(context.Background(), dir, nil, true)
	if err != nil {
		return err
	}
	if actual != want {
		return errors.New("原数据与切换前的备份摘要不符，已保留全部文件")
	}
	dst := filepath.Join(root, "current")
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		return errors.New("当前数据目录已存在或不可访问，取消找回")
	}
	return disk.Rename(dir, dst)
}
