package release

import (
	"archive/zip"
	"path/filepath"
	"strings"
)

// Spring archives often contain stored nested JARs. Deflate the outer stream
// without modifying JAR contents or the launcher's signature.
func packageMethod(name string) uint16 {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".gif", ".png", ".webp", ".mp4", ".webm", ".mp3", ".woff2", ".gz", ".br", ".zip", ".xz", ".txz", ".7z", ".zst":
		return zip.Store
	}
	return zip.Deflate
}

// CompressionSavings measures only bytes saved by the outer installer archive.
func CompressionSavings(path string) int64 {
	z, err := zip.OpenReader(path)
	if err != nil {
		return 0
	}
	defer z.Close()
	var n int64
	for _, f := range z.File {
		n += int64(f.UncompressedSize64) - int64(f.CompressedSize64)
	}
	return max(0, n)
}
