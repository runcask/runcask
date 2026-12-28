package artwork

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
)

// Draw the three stacked layers of the Studio mark at the requested resolution.
func Logo(n int) image.Image {
	dst := image.NewNRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			u := math.Abs((float64(x)+.5)/float64(n) - .5)
			v := (float64(y) + .5) / float64(n)
			ax := math.Max(0, u-.22)
			ay := math.Max(0, math.Abs(v-.5)-.22)
			if ax*ax+ay*ay > .20*.20 {
				continue
			}
			c := color.NRGBA{6, uint8(148 - 62*v), uint8(116 - 32*v), 255}
			if u < .268 {
				if math.Abs(v-.36) < .14-.52*u {
					c = color.NRGBA{230, 255, 247, 255}
				}
				if math.Abs(v-.50-.52*u) < .041 {
					c = color.NRGBA{149, 247, 209, 255}
				}
				if math.Abs(v-.63-.52*u) < .041 {
					c = color.NRGBA{86, 222, 174, 255}
				}
			}
			dst.SetNRGBA(x, y, c)
		}
	}
	return dst
}
func normalize(path string) (image.Image, error) {
	if path == "" {
		return Logo(256), nil
	}
	err := errors.New("请选择 32 至 2048 像素、文件不超过 8 MiB 的正方形 PNG 图标")
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Size() > 8<<20 {
		return nil, err
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, err
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, (8<<20)+1))
	if e != nil || len(b) > 8<<20 {
		return nil, err
	}
	cfg, e := png.DecodeConfig(bytes.NewReader(b))
	if e != nil || cfg.Width != cfg.Height || cfg.Width < 32 || cfg.Width > 2048 {
		return nil, err
	}
	src, e := png.Decode(bytes.NewReader(b))
	if e != nil {
		return nil, err
	}
	dst := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	for y := range 256 {
		for x := range 256 {
			dst.Set(x, y, src.At((x*2+1)*cfg.Width/512, (y*2+1)*cfg.Height/512))
		}
	}
	return dst, nil
}

// Encode only pixel data. A user-provided PNG's original metadata and path are not exported.
func ICO(path string) ([]byte, error) {
	img, e := normalize(path)
	if e != nil {
		return nil, e
	}
	var b bytes.Buffer
	if e = png.Encode(&b, img); e != nil {
		return nil, e
	}
	head := []byte{0, 0, 1, 0, 1, 0, 0, 0, 0, 0, 1, 0, 32, 0}
	head = binary.LittleEndian.AppendUint32(head, uint32(b.Len()))
	head = binary.LittleEndian.AppendUint32(head, 22)
	return append(head, b.Bytes()...), nil
}
