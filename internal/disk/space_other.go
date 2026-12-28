//go:build !darwin && !linux && !windows

package disk

func FreeBytes(string) (int64, bool) { return 0, false }
