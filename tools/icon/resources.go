package main

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"fmt"
	"os"
	"runcask/internal/artwork"
	"runcask/internal/detect"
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

func windowsResourceBlocks(program string) ([]int, [][]byte) {
	ico, e := artwork.ICO("")
	if e != nil {
		panic(e)
	}
	group := append(append([]byte(nil), ico[:18]...), 1, 0)
	manifest := []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
<assemblyIdentity version="` + detect.ToolVersion + `.0" processorArchitecture="amd64" name="Runcask.` + program + `" type="win32"/>
<dependency><dependentAssembly><assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="amd64" publicKeyToken="6595b64144ccf1df" language="*"/></dependentAssembly></dependency>
<trustInfo xmlns="urn:schemas-microsoft-com:asm.v3"><security><requestedPrivileges><requestedExecutionLevel level="asInvoker" uiAccess="false"/></requestedPrivileges></security></trustInfo>
<application xmlns="urn:schemas-microsoft-com:asm.v3"><windowsSettings><dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2</dpiAwareness></windowsSettings></application>
</assembly>`)
	return []int{3, 14, 24}, [][]byte{ico[22:], group, manifest}
}

// writeWindowsCOFF writes a standalone amd64 COFF object (.syso) containing the .rsrc
// section (icon, icon group, and PerMonitorV2 manifest) using only the Go standard library.
func writeWindowsCOFF(program, outPath string) error {
	types, blocks := windowsResourceBlocks(program)

	var rsrc bytes.Buffer
	put16 := func(buf *bytes.Buffer, v uint16) {
		var b [2]byte
		binary.LittleEndian.PutUint16(b[:], v)
		buf.Write(b[:])
	}
	put32 := func(buf *bytes.Buffer, v uint32) {
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], v)
		buf.Write(b[:])
	}

	// Root IMAGE_RESOURCE_DIRECTORY (16 bytes) + 3 directory entries (24 bytes) = 40 bytes.
	rsrc.Write(make([]byte, 12))
	put16(&rsrc, 0)
	put16(&rsrc, uint16(len(types)))
	for j, n := range types {
		put32(&rsrc, uint32(n))
		put32(&rsrc, 0x80000000+uint32(40+j*64))
	}

	// Per-type directories, language directories, and IMAGE_RESOURCE_DATA_ENTRY (64 bytes each).
	relocOffsets := make([]uint32, len(types))
	dataOffset := uint32(40 + 64*len(types))
	for j := range types {
		typeOff := uint32(40 + j*64)
		langOff := typeOff + 24
		entryOff := typeOff + 48
		relocOffsets[j] = entryOff

		// Type directory (16 bytes) + ID=1 entry (8 bytes)
		rsrc.Write(make([]byte, 12))
		put16(&rsrc, 0)
		put16(&rsrc, 1)
		put32(&rsrc, 1)
		put32(&rsrc, 0x80000000+langOff)

		// Language directory (16 bytes) + Lang=0 entry (8 bytes)
		rsrc.Write(make([]byte, 12))
		put16(&rsrc, 0)
		put16(&rsrc, 1)
		put32(&rsrc, 0)
		put32(&rsrc, entryOff)

		// IMAGE_RESOURCE_DATA_ENTRY (16 bytes): OffsetToData relocated by IMAGE_REL_AMD64_ADDR32NB.
		put32(&rsrc, dataOffset)
		put32(&rsrc, uint32(len(blocks[j])))
		put32(&rsrc, 0)
		put32(&rsrc, 0)

		dataOffset += uint32((len(blocks[j]) + 3) &^ 3)
	}

	// 4-byte aligned resource payload blocks.
	for _, blk := range blocks {
		for rsrc.Len()%4 != 0 {
			rsrc.WriteByte(0)
		}
		rsrc.Write(blk)
	}
	for rsrc.Len()%4 != 0 {
		rsrc.WriteByte(0)
	}

	rsrcBytes := rsrc.Bytes()
	const (
		coffHeaderSize    = 20
		sectionHeaderSize = 40
		relocSize         = 10
		machineAMD64      = 0x8664
		relAMD64Addr32NB  = 3
		scnRsrcChars      = 0x40300040 // INITIALIZED_DATA | ALIGN_4BYTES | MEM_READ
	)
	rawPtr := uint32(coffHeaderSize + sectionHeaderSize)
	relocPtr := rawPtr + uint32(len(rsrcBytes))
	symPtr := relocPtr + uint32(len(relocOffsets)*relocSize)

	var out bytes.Buffer
	// COFF file header (20 bytes)
	put16(&out, machineAMD64)
	put16(&out, 1) // NumberOfSections
	put32(&out, 0) // TimeDateStamp (deterministic)
	put32(&out, symPtr)
	put32(&out, 1) // NumberOfSymbols
	put16(&out, 0) // SizeOfOptionalHeader
	put16(&out, 0) // Characteristics

	// Section header for ".rsrc" (40 bytes)
	out.Write([]byte{'.', 'r', 's', 'r', 'c', 0, 0, 0})
	put32(&out, 0) // VirtualSize
	put32(&out, 0) // VirtualAddress
	put32(&out, uint32(len(rsrcBytes)))
	put32(&out, rawPtr)
	put32(&out, relocPtr)
	put32(&out, 0) // PointerToLinenumbers
	put16(&out, uint16(len(relocOffsets)))
	put16(&out, 0) // NumberOfLinenumbers
	put32(&out, scnRsrcChars)

	// Section raw data
	out.Write(rsrcBytes)

	// Relocations (10 bytes each) referencing symbol 0 (".rsrc")
	for _, va := range relocOffsets {
		put32(&out, va)
		put32(&out, 0) // SymbolTableIndex (.rsrc)
		put16(&out, relAMD64Addr32NB)
	}

	// Symbol table: 1 section symbol for ".rsrc" (18 bytes)
	out.Write([]byte{'.', 'r', 's', 'r', 'c', 0, 0, 0})
	put32(&out, 0) // Value
	put16(&out, 1) // SectionNumber (1-based)
	put16(&out, 0) // Type
	out.WriteByte(3) // StorageClass = IMAGE_SYM_CLASS_STATIC
	out.WriteByte(0) // NumberOfAuxSymbols

	// Empty COFF string table (4-byte length = 4)
	put32(&out, 4)

	return os.WriteFile(outPath, out.Bytes(), 0600)
}

// Emit a single COFF resource section with one language per resource.
// clang handles the IMAGE_REL_AMD64_ADDR32NB fixups, the Go linker the RVAs.
func windowsResources(program string) {
	types, blocks := windowsResourceBlocks(program)
	fmt.Println(`.section .rsrc,"dr"
base:
.zero 12
.short 0,3`)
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
