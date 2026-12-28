package probe

import (
	"io/fs"
	"os"
	"path"
	"strings"
)

func spaFallback(root *os.Root, p string) bool {
	name := strings.TrimSuffix(strings.TrimPrefix(p, "/"), "/")
	if !fs.ValidPath(name) || strings.ContainsAny(name, ":\\") {
		return false
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".js", ".mjs", ".css", ".json", ".map", ".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp", ".ico", ".woff2", ".woff", ".wasm", ".xml", ".txt", ".html":
		return false
	}
	_, e := root.Stat(name)
	return os.IsNotExist(e)
}
