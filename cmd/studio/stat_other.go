//go:build !darwin

package main

import (
	"fmt"
	"io"
	"os"
)

func writeStatMeta(w io.Writer, st os.FileInfo) {
	fmt.Fprintf(w, "%d\x00%d\x00%s\n", st.Size(), st.ModTime().UnixNano(), st.Mode().String())
}
