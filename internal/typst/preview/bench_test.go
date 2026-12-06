package preview

import (
	"image"
	"image/color"
	"testing"
	"time"
)

// makeRealisticPage synthesizes an anti-aliased document page with margins,
// dark headings, gray body text lines, and colored diagram accents so Sixel
// quantization, cropping, scaling, and PNG compression match real Typst pages.
func makeRealisticPage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
		img.Pix[i+1] = 255
		img.Pix[i+2] = 255
		img.Pix[i+3] = 255
	}
	marginX := w / 10
	marginY := h / 12
	// Simulate anti-aliased text lines with varied gray levels and colored accents.
	for y := marginY; y < h-marginY; y++ {
		lineMod := (y - marginY) % 24
		if lineMod >= 14 {
			continue
		}
		rowOff := y * img.Stride
		for x := marginX; x < w-marginX; x++ {
			glyph := (x*7 + y*13) % 19
			if glyph < 6 {
				v := uint8(20 + ((x + y) % 180))
				off := rowOff + x*4
				if (y/120)%4 == 0 {
					img.Pix[off] = v / 2
					img.Pix[off+1] = v / 2
					img.Pix[off+2] = uint8(min(255, int(v)+60))
				} else {
					img.Pix[off] = v
					img.Pix[off+1] = v
					img.Pix[off+2] = v
				}
			}
		}
	}
	// Add a colored accent box for multi-color Sixel bands.
	boxColor := color.RGBA{R: 30, G: 110, B: 200, A: 255}
	for y := h / 3; y < h/3+80 && y < h; y++ {
		for x := marginX; x < marginX+240 && x < w; x++ {
			c := boxColor
			c.R = uint8((int(c.R) + (x-marginX)/2) % 256)
			c.G = uint8((int(c.G) + (y-h/3)*2) % 256)
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func BenchmarkEncodeSixel800x1000(b *testing.B) {
	img := makeRealisticPage(800, 1000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := EncodeSixel(img)
		if len(out) == 0 {
			b.Fatal("empty sixel output")
		}
	}
}

func BenchmarkEncodeKitty800x1000(b *testing.B) {
	img := makeRealisticPage(800, 1000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := EncodeKittyWithPassthrough(img, false)
		if len(out) == 0 {
			b.Fatal("empty kitty output")
		}
	}
}

func BenchmarkScaleAreaA4Downscale(b *testing.B) {
	src := makeRealisticPage(1190, 1684)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := scaleArea(src, 720, true)
		if out == nil {
			b.Fatal("nil scaled output")
		}
	}
}

func BenchmarkScaleAreaZoom250(b *testing.B) {
	src := makeRealisticPage(800, 1100)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := scaleArea(src, 1800, false)
		if out == nil {
			b.Fatal("nil scaled output")
		}
	}
}

func BenchmarkCropWhitespaceA4(b *testing.B) {
	src := makeRealisticPage(1190, 1684)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, _, _ := cropWhitespaceWithBounds(src, 24)
		if out == nil {
			b.Fatal("nil cropped output")
		}
	}
}

func BenchmarkRenderViewportScrollSixel(b *testing.B) {
	p1 := makeRealisticPage(800, 1100)
	p2 := makeRealisticPage(800, 1100)
	deck := NewDocumentDeckFromImages([]*image.RGBA{p1, p2}, time.Millisecond)
	defer deck.Close()
	// Warm scaled pages once.
	if _, err := deck.RenderViewportCached(640, 640, 700, 0, 0, false, false, ProtocolSixel, nil); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		scrollY := (i * 40) % 600
		if _, err := deck.RenderViewportCached(640, 640, 700, scrollY, 0, false, false, ProtocolSixel, nil); err != nil {
			b.Fatal(err)
		}
	}
}
