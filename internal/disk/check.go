package disk

import (
	"archive/zip"
	"errors"
	"fmt"
	"math"
)

func Check(dir, action string, needed int64) error {
	available, known := FreeBytes(dir)
	return check(action, needed, available, known)
}
func check(action string, needed, available int64, known bool) error {
	if needed < 0 {
		return errors.New("容量估算异常")
	}
	if known && needed > available {
		return fmt.Errorf("DISK %s预计需要 %.1f MiB，当前磁盘仅剩 %.1f MiB。请释放空间后重试", action, float64(needed)/(1<<20), float64(available)/(1<<20))
	}
	return nil
}
func CheckArchive(dir, action string, files []*zip.File, skip func(string) bool) error {
	var total int64
	for _, f := range files {
		if f.FileInfo().IsDir() || skip != nil && skip(f.Name) {
			continue
		}
		if f.UncompressedSize64 > uint64(math.MaxInt64-total) {
			return errors.New("解包大小异常")
		}
		total += int64(f.UncompressedSize64)
	}
	return Check(dir, action, total)
}
