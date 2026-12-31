// Command icon writes the Runcask icon for the local macOS application.
package main

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"os"
	"runcask/internal/artwork"
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == "--verify-windows" {
		verifyResources(os.Args[2])
		return
	}
	if len(os.Args) == 4 && os.Args[1] == "--windows-syso" {
		if os.Args[2] != "setup" && os.Args[2] != "studio" {
			panic("unknown Windows program")
		}
		if e := writeWindowsCOFF(os.Args[2], os.Args[3]); e != nil {
			panic(e)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "--windows" {
		if os.Args[2] != "setup" && os.Args[2] != "studio" {
			panic("unknown Windows program")
		}
		windowsResources(os.Args[2])
		return
	}
	b := []byte("icns    ")
	for _, size := range []struct {
		name string
		n    int
	}{{"icp4", 16}, {"icp5", 32}, {"icp6", 64}, {"ic07", 128}, {"ic08", 256}, {"ic09", 512}, {"ic10", 1024}} {
		var p bytes.Buffer
		if e := png.Encode(&p, artwork.MacLogo(size.n)); e != nil {
			panic(e)
		}
		b = append(b, size.name...)
		b = binary.BigEndian.AppendUint32(b, uint32(p.Len()+8))
		b = append(b, p.Bytes()...)
	}
	binary.BigEndian.PutUint32(b[4:8], uint32(len(b)))
	if e := os.WriteFile(os.Args[1], b, 0600); e != nil {
		panic(e)
	}
}
