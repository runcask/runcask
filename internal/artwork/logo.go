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

type point struct{ x, y float64 }

var (
	tealBg = color.NRGBA{0x10, 0x69, 0x5C, 255}
	markFg = color.NRGBA{0xF4, 0xFF, 0xFB, 255}

	// Exact 02-teal-refined vector geometry in 0..100 SVG coordinates.
	markOuterLarge = []point{
		{22, 83}, {22, 17}, {59, 17}, {77, 27.39}, {77, 51.61},
		{63, 59.69}, {80, 83}, {60, 83}, {46, 63.8}, {39, 59.76}, {39, 83},
	}
	cubeTop = []point{
		{50, 24}, {61.625, 30.71}, {50, 37.42}, {38.375, 30.71},
	}
	cubeLeft = []point{
		{36.75, 33.52}, {48.375, 40.23}, {48.375, 53.65}, {36.75, 46.94},
	}
	cubeRight = []point{
		{63.25, 33.52}, {51.625, 40.23}, {51.625, 53.65}, {63.25, 46.94},
	}

	// Small-size (<=24px) simplified R + hexagonal counter from sizes/icon-16.svg.
	markOuterSmall = []point{
		{18.75, 81.25}, {18.75, 18.75}, {59, 18.75}, {75, 28}, {75, 51},
		{62, 58.5}, {79, 81.25}, {59, 81.25}, {44, 62}, {37.5, 58.25}, {37.5, 81.25},
	}
	hexSmall = []point{
		{50, 25}, {62.5, 32}, {62.5, 47}, {50, 54}, {37.5, 47}, {37.5, 32},
	}
)

// inSquircle evaluates the exact cubic Bezier squircle from 02-teal-refined/app.svg:
// M50 0 C72 0 83 0 91.5 8.5 S100 28 100 50 ...
func inSquircle(x, y float64) bool {
	dx := math.Abs(x - 50)
	dy := math.Abs(y - 50)
	a, b := dx, dy
	if dy > dx {
		a, b = dy, dx
	}
	if a > 50 {
		return false
	}
	if a <= 41.5 {
		return true
	}
	t := math.Cbrt((50 - a) / 8.5)
	omt := 1 - t
	bMax := 3*omt*omt*t*22 + 3*omt*t*t*33 + t*t*t*41.5
	return b <= bMax
}

func inPoly(x, y float64, poly []point) bool {
	inside := false
	j := len(poly) - 1
	for i := range poly {
		xi, yi := poly[i].x, poly[i].y
		xj, yj := poly[j].x, poly[j].y
		if ((yi > y) != (yj > y)) && (x < (xj-xi)*(y-yi)/(yj-yi)+xi) {
			inside = !inside
		}
		j = i
	}
	return inside
}

func inMark(x, y float64, small bool) bool {
	if small {
		return inPoly(x, y, markOuterSmall) && !inPoly(x, y, hexSmall)
	}
	return inPoly(x, y, markOuterLarge) &&
		!inPoly(x, y, cubeTop) &&
		!inPoly(x, y, cubeLeft) &&
		!inPoly(x, y, cubeRight)
}

func renderLogo(n int, scale float64) image.Image {
	dst := image.NewNRGBA(image.Rect(0, 0, n, n))
	if n <= 0 {
		return dst
	}
	small := n <= 24
	const samples = 4
	const invSamples = 1.0 / samples
	const totalSamples = samples * samples
	invScale := 100.0 / (float64(n) * scale)
	offset := 50.0 * (1.0 - 1.0/scale)

	for y := range n {
		for x := range n {
			bgHits := 0
			fgHits := 0
			for sy := range samples {
				py := (float64(y)+(float64(sy)+0.5)*invSamples)*invScale + offset
				for sx := range samples {
					px := (float64(x)+(float64(sx)+0.5)*invSamples)*invScale + offset
					if !inSquircle(px, py) {
						continue
					}
					bgHits++
					if inMark(px, py, small) {
						fgHits++
					}
				}
			}
			if bgHits == 0 {
				continue
			}
			// Premultiplied blend of fg and bg inside covered squircle samples.
			bgOnly := bgHits - fgHits
			r := (bgOnly*int(tealBg.R) + fgHits*int(markFg.R) + bgHits/2) / bgHits
			g := (bgOnly*int(tealBg.G) + fgHits*int(markFg.G) + bgHits/2) / bgHits
			b := (bgOnly*int(tealBg.B) + fgHits*int(markFg.B) + bgHits/2) / bgHits
			a := (bgHits*255 + totalSamples/2) / totalSamples
			dst.SetNRGBA(x, y, color.NRGBA{uint8(r), uint8(g), uint8(b), uint8(a)})
		}
	}
	return dst
}

// Logo draws the finalized full-bleed Runcask 02-teal-refined icon at resolution n x n.
func Logo(n int) image.Image {
	return renderLogo(n, 1.0)
}

// MacLogo draws the Runcask icon with Apple HIG optical Dock padding for macOS .icns bundles.
func MacLogo(n int) image.Image {
	scale := 0.83
	if n <= 32 {
		scale = 0.92
	}
	return renderLogo(n, scale)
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
		return nil, e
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

func scaleSquare(src image.Image, n int) image.Image {
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		sy := bounds.Min.Y + (y*2+1)*h/(2*n)
		for x := range n {
			sx := bounds.Min.X + (x*2+1)*w/(2*n)
			dst.Set(x, y, src.At(sx, sy))
		}
	}
	return dst
}

// ICNS encodes a valid Apple .icns icon container using only PNG chunks.
// When path is empty it renders the vector Runcask macOS icon at all standard sizes;
// when path is set it validates and re-encodes only pixel data (stripping metadata).
func ICNS(path string) ([]byte, error) {
	var custom image.Image
	if path != "" {
		var err error
		custom, err = normalize(path)
		if err != nil {
			return nil, err
		}
	}
	sizes := []struct {
		name string
		n    int
	}{
		{"icp4", 16},
		{"icp5", 32},
		{"icp6", 64},
		{"ic07", 128},
		{"ic08", 256},
	}
	if custom == nil {
		sizes = append(sizes,
			struct {
				name string
				n    int
			}{"ic09", 512},
			struct {
				name string
				n    int
			}{"ic10", 1024},
		)
	}
	out := []byte("icns    ")
	for _, sz := range sizes {
		var img image.Image
		if custom == nil {
			img = MacLogo(sz.n)
		} else {
			img = scaleSquare(custom, sz.n)
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			return nil, err
		}
		out = append(out, sz.name...)
		out = binary.BigEndian.AppendUint32(out, uint32(buf.Len()+8))
		out = append(out, buf.Bytes()...)
	}
	binary.BigEndian.PutUint32(out[4:8], uint32(len(out)))
	return out, nil
}
