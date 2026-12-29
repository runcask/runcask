//go:build darwin

package main

import (
	"fmt"
	"io"
	"os"
	"syscall"
)

func writeStatMeta(w io.Writer, st os.FileInfo) {
	fmt.Fprintf(w, "%d\x00%d\x00%s", st.Size(), st.ModTime().UnixNano(), st.Mode().String())
	if raw, ok := st.Sys().(*syscall.Stat_t); ok {
		fmt.Fprintf(w, "\x00%d\x00%d:%d", raw.Ino, raw.Ctimespec.Sec, raw.Ctimespec.Nsec)
	}
	w.Write([]byte{'\n'})
}
