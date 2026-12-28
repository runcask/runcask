package main

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"fmt"
	"project2app/internal/artwork"
	"project2app/internal/detect"
)

func verifyResources(path string) {
	f, e := pe.Open(path)
	if e != nil {
		panic(e)
	}
	defer f.Close()
	s := f.Section(".rsrc")
	if s == nil {
		panic("missing setup resources")
	}
	b, e := s.Data()
	if e != nil {
		panic(e)
	}
	read := func(n uint32) uint32 { return binary.LittleEndian.Uint32(b[n:]) }
	for j, want := range [][]byte{{137, 80, 78, 71}, {0, 0, 1, 0, 1, 0}, []byte("<?xml")} {
		typ := read(20+8*uint32(j)) & 0x7fffffff
		lang := read(typ+20) & 0x7fffffff
		entry := read(lang + 20)
		start, size := read(entry)-s.VirtualAddress, read(entry+4)
		if uint64(start)+uint64(size) > uint64(len(b)) || !bytes.HasPrefix(b[start:start+size], want) {
			panic("invalid Windows icon or manifest")
		}
		if j == 2 && !bytes.Contains(b[start:start+size], []byte(`<assemblyIdentity version="`+detect.ToolVersion+`.0"`)) {
			panic("Windows manifest version mismatch")
		}
	}
}

// Emit a single COFF resource section with one language per resource.
// clang handles the IMAGE_REL_AMD64_ADDR32NB fixups, the Go linker the RVAs.
func windowsResources(program string) {
	ico, e := artwork.ICO("")
	if e != nil {
		panic(e)
	}
	group := append(append([]byte(nil), ico[:18]...), 1, 0)
	manifest := []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
<assemblyIdentity version="` + detect.ToolVersion + `.0" processorArchitecture="amd64" name="Project2App.` + program + `" type="win32"/>
<dependency><dependentAssembly><assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="amd64" publicKeyToken="6595b64144ccf1df" language="*"/></dependentAssembly></dependency>
<trustInfo xmlns="urn:schemas-microsoft-com:asm.v3"><security><requestedPrivileges><requestedExecutionLevel level="asInvoker" uiAccess="false"/></requestedPrivileges></security></trustInfo>
<application xmlns="urn:schemas-microsoft-com:asm.v3"><windowsSettings><dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2</dpiAwareness></windowsSettings></application>
</assembly>`)
	fmt.Println(`.section .rsrc,"dr"
base:
.zero 12
.short 0,3`)
	types := []int{3, 14, 24}
	blocks := [][]byte{ico[22:], group, manifest}
	for _, n := range types {
		fmt.Printf(".long %d,0x80000000+type%d-base\n", n, n)
	}
	offset := 40 + 64*len(types)
	for j, n := range types {
		fmt.Printf("type%d:\n.zero 12\n.short 0,1\n.long 1,0x80000000+lang%d-base\n", n, n)
		fmt.Printf("lang%d:\n.zero 12\n.short 0,1\n.long 0,entry%d-base\n", n, n)
		fmt.Printf("entry%d:\n.rva base+%d\n.long %d,0,0\n", n, offset, len(blocks[j]))
		offset += (len(blocks[j]) + 3) &^ 3
	}
	for j, n := range types {
		fmt.Printf(".balign 4\ndata%d:\n", n)
		for _, v := range blocks[j] {
			fmt.Printf(".byte %d\n", v)
		}
	}
}
