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
}
