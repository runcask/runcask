package artwork

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestICO(t *testing.T) {
	b, e := ICO("")
	if e != nil {
		t.Fatal(e)
	}
	if int(binary.LittleEndian.Uint32(b[14:])) != len(b)-22 {
		t.Fatal("size")
	}
	im, e := png.Decode(bytes.NewReader(b[22:]))
	if e != nil || im.Bounds().Dx() != 256 {
		t.Fatal("icon")
	}
	path := filepath.Join(t.TempDir(), "输入.png")
	for _, n := range []int{31, 32} {
		var imageData bytes.Buffer
		if e = png.Encode(&imageData, image.NewRGBA(image.Rect(0, 0, n, n))); e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(path, imageData.Bytes(), 0600); e != nil {
			t.Fatal(e)
		}
		if _, e = ICO(path); (n == 32) != (e == nil) {
			t.Fatal(n, e)
		}
	}

	// Verify finalized 02-teal-refined logo geometry (squircle + R + isometric cube cutout) and MacLogo padding.
	full := Logo(256)
	_, _, _, cornerA := full.At(0, 0).RGBA()
	if cornerA != 0 {
		t.Fatalf("expected transparent outer corner, got alpha=%d", cornerA)
	}
	cr, cg, cb, ca := full.At(128, 25).RGBA() // inside top teal border
	if ca == 0 || cr>>8 != 0x10 || cg>>8 != 0x69 || cb>>8 != 0x5C {
		t.Fatalf("expected #10695C teal background, got #%02x%02x%02x a=%d", cr>>8, cg>>8, cb>>8, ca>>8)
	}
	cr, cg, cb, ca = full.At(76, 128).RGBA() // inside vertical stem of white R
	if ca == 0 || cr>>8 != 0xF4 || cg>>8 != 0xFF || cb>>8 != 0xFB {
		t.Fatalf("expected #F4FFFB white R stem, got #%02x%02x%02x a=%d", cr>>8, cg>>8, cb>>8, ca>>8)
	}
	cr, cg, cb, ca = full.At(128, 78).RGBA() // inside isometric cube top-face teal cutout
	if ca == 0 || cr>>8 != 0x10 || cg>>8 != 0x69 || cb>>8 != 0x5C {
		t.Fatalf("expected #10695C cube cutout inside R, got #%02x%02x%02x a=%d", cr>>8, cg>>8, cb>>8, ca>>8)
	}
	mac := MacLogo(256)
	_, _, _, padA := mac.At(10, 128).RGBA() // inside ~8.5% Dock optical margin
	if padA != 0 {
		t.Fatalf("expected transparent macOS Dock margin in MacLogo, got alpha=%d", padA)
	}
}

func TestICNS(t *testing.T) {
	b, err := ICNS("")
	if err != nil {
		t.Fatal(err)
	}
	if len(b) < 16 || string(b[:4]) != "icns" || int(binary.BigEndian.Uint32(b[4:8])) != len(b) {
		t.Fatalf("invalid default ICNS header: len=%d magic=%q", len(b), string(b[:4]))
	}
	p := filepath.Join(t.TempDir(), "custom.png")
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 128, 128))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	custom, err := ICNS(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(custom) < 16 || string(custom[:4]) != "icns" || int(binary.BigEndian.Uint32(custom[4:8])) != len(custom) {
		t.Fatalf("invalid custom ICNS header: len=%d", len(custom))
	}
}
