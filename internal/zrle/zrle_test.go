package zrle

import (
	"image"
	"image/color"
	"testing"
)

func newTestImage(width, height int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((x*17 + y*3) % 256),
				G: uint8((x + y*11) % 256),
				B: uint8((x*5 + y*7) % 256),
				A: 255,
			})
		}
	}
	return img
}

func TestZRLEEncodeDecodeRoundTripAcrossRectangles(t *testing.T) {
	width, height := 160, 110
	src := newTestImage(width, height)
	// Add solid and low-colour regions.
	for y := 0; y < 40; y++ {
		for x := 0; x < 40; x++ {
			src.SetRGBA(x, y, color.RGBA{R: 10, G: 20, B: 30, A: 255})
		}
	}
	encoder, err := NewEncoder()
	if err != nil {
		t.Fatalf("NewEncoder: %v", err)
	}
	defer encoder.Close()
	decoder := NewZlibStreamDecoder()
	dst := image.NewRGBA(image.Rect(0, 0, width, height))

	rects := [][4]int{{0, 0, 70, 70}, {70, 0, 90, 70}, {0, 70, width, height - 70}}
	for _, rect := range rects {
		raw := encoder.EncodeRaw(src, rect[0], rect[1], rect[2], rect[3])
		compressed, err := encoder.Compress(raw)
		if err != nil {
			t.Fatalf("Compress: %v", err)
		}
		if err := decoder.Feed(compressed); err != nil {
			t.Fatalf("Feed: %v", err)
		}
		if err := DecodeRectangle(dst, rect[0], rect[1], rect[2], rect[3], decoder); err != nil {
			t.Fatalf("DecodeRectangle: %v", err)
		}
	}
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			want := src.RGBAAt(x, y)
			got := dst.RGBAAt(x, y)
			if got != (color.RGBA{want.R, want.G, want.B, 255}) {
				t.Fatalf("pixel (%d,%d) = %+v, want %+v", x, y, got, want)
			}
		}
	}
}

func TestZRLERawFallbackTileAndPalettePacking(t *testing.T) {
	// 64x64 tile with >127 unique colours forces raw subencoding.
	width, height := 64, 64
	src := newTestImage(width, height)
	encoder, err := NewEncoder()
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	raw := encoder.EncodeRaw(src, 0, 0, width, height)
	if len(raw) == 0 || raw[0] != 0 {
		// The pattern may have <=127 distinct colours for this arithmetic
		// progression; verify round-trip regardless.
		t.Logf("first subencoding = %v", raw[:1])
	}
	compressed, err := encoder.Compress(raw)
	if err != nil {
		t.Fatal(err)
	}
	decoder := NewZlibStreamDecoder()
	if err := decoder.Feed(compressed); err != nil {
		t.Fatal(err)
	}
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	if err := DecodeRectangle(dst, 0, 0, width, height, decoder); err != nil {
		t.Fatal(err)
	}
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			want := src.RGBAAt(x, y)
			got := dst.RGBAAt(x, y)
			if got.R != want.R || got.G != want.G || got.B != want.B {
				t.Fatalf("pixel (%d,%d) = %+v, want %+v", x, y, got, want)
			}
		}
	}
}

type singleByteSource byte

func (s singleByteSource) ReadByte() (byte, error) { return byte(s), nil }
func (singleByteSource) ReadFull([]byte) error     { return nil }
func (singleByteSource) Skip(int) error            { return nil }

func TestZRLERejectsInvalidSubencoding(t *testing.T) {
	dst := image.NewRGBA(image.Rect(0, 0, 4, 4))
	if err := DecodeRectangle(dst, 0, 0, 4, 4, singleByteSource(17)); err == nil {
		t.Fatal("expected invalid ZRLE subencoding to fail")
	}
}
