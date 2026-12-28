package main

import (
	"archive/zip"
	"io"
	"project2app/internal/release"
	"strconv"
)

func welcomeButtons(kind int) uint32 {
	const yesNo = 2 | 4
	if kind == cancelable {
		return yesNo | 8
	}
	return yesNo
}
func progressColor(s string) uintptr {
	if len(s) != 7 || s[0] != '#' {
		return 0x5c6910
	}
	n, e := strconv.ParseUint(s[1:], 16, 24)
	if e != nil {
		return 0x5c6910
	}
	return uintptr(n>>16 | n&0xff00 | (n&255)<<16)
}
func welcome(src string, p release.Product, caption, message string, kind int) int {
	fallback := func() int { return dialog(caption, message, kind|info) }
	z, e := zip.OpenReader(src)
	if e != nil {
		return fallback()
	}
	defer z.Close()
	file, e := z.Open("product.ico")
	if e != nil {
		return fallback()
	}
	ico, e := io.ReadAll(io.LimitReader(file, 512<<10))
	file.Close()
	if e != nil || len(ico) < 22 {
		return fallback()
	}
	return nativeWelcome(ico, caption, message, kind)
}
