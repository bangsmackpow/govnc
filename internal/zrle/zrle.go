// Package zrle implements RFB ZRLE (encoding 16) tile encoding/decoding and
// the incremental DEFLATE stream used across ZRLE rectangles.
package zrle

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"image"
)

const (
	tileSize       = 64
	bytesPerCPixel = 3
	maxPalette     = 127
)

// DecoderSource supplies decompressed ZRLE tile bytes. Both the incremental
// DeflateDecoder and a wire reader wrapper implement it.
type DecoderSource interface {
	ReadByte() (byte, error)
	ReadFull([]byte) error
	Skip(int) error
}

// DecodeRectangle decodes a ZRLE rectangle into img. img uses the normal RGBA
// layout; wire CPIXELs are three bytes B,G,R.
func DecodeRectangle(img *image.RGBA, x, y, width, height int, src DecoderSource) error {
	if width <= 0 || height <= 0 {
		return nil
	}
	if img == nil {
		return errors.New("nil ZRLE framebuffer")
	}
	palette := make([]byte, maxPalette*bytesPerCPixel)
	tile := make([]byte, tileSize*bytesPerCPixel)
	for tileY := 0; tileY < height; tileY += tileSize {
		th := min(tileSize, height-tileY)
		for tileX := 0; tileX < width; tileX += tileSize {
			tw := min(tileSize, width-tileX)
			tx := x + tileX
			ty := y + tileY
			subencoding, err := src.ReadByte()
			if err != nil {
				return err
			}
			switch {
			case subencoding == 0:
				if err := decodeRawTile(img, tx, ty, tw, th, src, tile); err != nil {
					return err
				}
			case subencoding == 1:
				if err := src.ReadFull(tile[:bytesPerCPixel]); err != nil {
					return err
				}
				fillRect(img, tx, ty, tw, th, tile[0], tile[1], tile[2])
			case subencoding >= 2 && subencoding <= 16:
				paletteSize := int(subencoding)
				if err := src.ReadFull(palette[:paletteSize*bytesPerCPixel]); err != nil {
					return err
				}
				if err := decodePackedPaletteTile(img, tx, ty, tw, th, palette, paletteSize, src, tile); err != nil {
					return err
				}
			case subencoding == 128:
				if err := decodePlainRLETile(img, tx, ty, tw, th, src, tile); err != nil {
					return err
				}
			case subencoding >= 130 && subencoding <= 255:
				paletteSize := int(subencoding) - 128
				if err := src.ReadFull(palette[:paletteSize*bytesPerCPixel]); err != nil {
					return err
				}
				if err := decodePaletteRLETile(img, tx, ty, tw, th, palette, paletteSize, src); err != nil {
					return err
				}
			default:
				return fmt.Errorf("invalid ZRLE tile subencoding %d", subencoding)
			}
		}
	}
	return nil
}

func decodeRawTile(img *image.RGBA, x, y, width, height int, src DecoderSource, tile []byte) error {
	rowBytes := width * bytesPerCPixel
	for row := 0; row < height; row++ {
		if err := src.ReadFull(tile[:rowBytes]); err != nil {
			return err
		}
		for col := 0; col < width; col++ {
			p := col * bytesPerCPixel
			setPixel(img, x+col, y+row, tile[p], tile[p+1], tile[p+2])
		}
	}
	return nil
}

func decodePackedPaletteTile(img *image.RGBA, x, y, width, height int, palette []byte, paletteSize int, src DecoderSource, tile []byte) error {
	var bitsPerPixel int
	switch {
	case paletteSize == 2:
		bitsPerPixel = 1
	case paletteSize <= 4:
		bitsPerPixel = 2
	default:
		bitsPerPixel = 4
	}
	pixelsPerByte := 8 / bitsPerPixel
	mask := (1 << bitsPerPixel) - 1
	rowBytes := (width + pixelsPerByte - 1) / pixelsPerByte
	for row := 0; row < height; row++ {
		if err := src.ReadFull(tile[:rowBytes]); err != nil {
			return err
		}
		for col := 0; col < width; col++ {
			bitPos := col * bitsPerPixel
			packed := tile[bitPos>>3]
			shift := 8 - bitsPerPixel - (bitPos & 7)
			index := (int(packed) >> shift) & mask
			if index >= paletteSize {
				return fmt.Errorf("invalid ZRLE palette index %d", index)
			}
			p := index * bytesPerCPixel
			setPixel(img, x+col, y+row, palette[p], palette[p+1], palette[p+2])
		}
	}
	return nil
}

func decodePlainRLETile(img *image.RGBA, x, y, width, height int, src DecoderSource, tile []byte) error {
	total := width * height
	position := 0
	for position < total {
		if err := src.ReadFull(tile[:bytesPerCPixel]); err != nil {
			return err
		}
		run, err := readRunLength(src)
		if err != nil {
			return err
		}
		if run > total-position {
			return errors.New("ZRLE RLE run exceeds the tile size")
		}
		fillTileRun(img, x, y, width, height, position, run, tile[0], tile[1], tile[2])
		position += run
	}
	return nil
}

func decodePaletteRLETile(img *image.RGBA, x, y, width, height int, palette []byte, paletteSize int, src DecoderSource) error {
	total := width * height
	position := 0
	for position < total {
		indexByte, err := src.ReadByte()
		if err != nil {
			return err
		}
		index := int(indexByte & 0x7F)
		run := 1
		if indexByte&0x80 != 0 {
			run, err = readRunLength(src)
			if err != nil {
				return err
			}
		}
		if index >= paletteSize {
			return fmt.Errorf("invalid ZRLE RLE palette index %d", index)
		}
		if run > total-position {
			return errors.New("ZRLE palette RLE run exceeds the tile size")
		}
		p := index * bytesPerCPixel
		fillTileRun(img, x, y, width, height, position, run, palette[p], palette[p+1], palette[p+2])
		position += run
	}
	return nil
}

func readRunLength(src DecoderSource) (int, error) {
	run := 1
	for {
		value, err := src.ReadByte()
		if err != nil {
			return 0, err
		}
		run += int(value)
		if run > 65536 {
			return 0, errors.New("ZRLE run length is unreasonably large")
		}
		if value != 255 {
			return run, nil
		}
	}
}

func fillTileRun(img *image.RGBA, tileX, tileY, tileWidth, tileHeight, start, run int, b, g, r byte) {
	position := start
	remaining := run
	for remaining > 0 {
		row := position / tileWidth
		col := position - row*tileWidth
		take := min(remaining, tileWidth-col)
		if row < tileHeight {
			fillRect(img, tileX+col, tileY+row, take, 1, b, g, r)
		}
		position += take
		remaining -= take
	}
}

func fillRect(img *image.RGBA, x, y, width, height int, b, g, r byte) {
	bounds := img.Bounds()
	x0 := max(bounds.Min.X, x)
	y0 := max(bounds.Min.Y, y)
	x1 := min(bounds.Max.X, x+width)
	y1 := min(bounds.Max.Y, y+height)
	if x1 <= x0 || y1 <= y0 {
		return
	}
	for py := y0; py < y1; py++ {
		row := img.Pix[img.PixOffset(x0, py):img.PixOffset(x1, py)]
		for i := 0; i+3 < len(row); i += 4 {
			row[i] = r
			row[i+1] = g
			row[i+2] = b
			row[i+3] = 255
		}
	}
}

func setPixel(img *image.RGBA, x, y int, b, g, r byte) {
	if !image.Pt(x, y).In(img.Bounds()) {
		return
	}
	offset := img.PixOffset(x, y)
	img.Pix[offset] = r
	img.Pix[offset+1] = g
	img.Pix[offset+2] = b
	img.Pix[offset+3] = 255
}

// Encoder builds ZRLE tile data from RGBA images and compresses rectangles onto
// one connection-wide zlib/DEFLATE stream with sync flush boundaries.
type Encoder struct {
	raw        bytes.Buffer
	compressed bytes.Buffer
	zlibWriter *zlib.Writer
}

func NewEncoder() (*Encoder, error) {
	e := &Encoder{}
	writer, err := zlib.NewWriterLevel(&e.compressed, zlib.BestSpeed)
	if err != nil {
		return nil, err
	}
	e.zlibWriter = writer
	return e, nil
}

// EncodeRaw encodes a rectangle's ZRLE tiles into raw uncompressed tile bytes.
func (e *Encoder) EncodeRaw(img *image.RGBA, x, y, width, height int) []byte {
	e.raw.Reset()
	if width <= 0 || height <= 0 || img == nil {
		return e.raw.Bytes()
	}
	for tileY := 0; tileY < height; tileY += tileSize {
		th := min(tileSize, height-tileY)
		for tileX := 0; tileX < width; tileX += tileSize {
			tw := min(tileSize, width-tileX)
			e.encodeTile(img, x+tileX, y+tileY, tw, th)
		}
	}
	return e.raw.Bytes()
}

func (e *Encoder) encodeTile(img *image.RGBA, x, y, width, height int) {
	total := width * height
	pixels := make([]byte, 0, total*bytesPerCPixel)
	for row := 0; row < height; row++ {
		for col := 0; col < width; col++ {
			if !image.Pt(x+col, y+row).In(img.Bounds()) {
				pixels = append(pixels, 0, 0, 0)
				continue
			}
			offset := img.PixOffset(x+col, y+row)
			pixels = append(pixels, img.Pix[offset+2], img.Pix[offset+1], img.Pix[offset])
		}
	}
	solid := true
	for i := bytesPerCPixel; i < len(pixels); i += bytesPerCPixel {
		if pixels[i] != pixels[0] || pixels[i+1] != pixels[1] || pixels[i+2] != pixels[2] {
			solid = false
			break
		}
	}
	if solid {
		e.raw.WriteByte(1)
		e.raw.Write(pixels[:bytesPerCPixel])
		return
	}

	palette := make([]byte, 0, maxPalette*bytesPerCPixel)
	indices := make([]byte, total)
	colors := make(map[uint32]byte, maxPalette)
	paletteOverflow := false
	for pixel := 0; pixel < total; pixel++ {
		p := pixel * bytesPerCPixel
		key := uint32(pixels[p])<<16 | uint32(pixels[p+1])<<8 | uint32(pixels[p+2])
		index, ok := colors[key]
		if !ok {
			if len(colors) >= maxPalette {
				paletteOverflow = true
				break
			}
			index = byte(len(colors))
			colors[key] = index
			palette = append(palette, pixels[p], pixels[p+1], pixels[p+2])
		}
		indices[pixel] = index
	}
	if paletteOverflow {
		e.raw.WriteByte(0)
		e.raw.Write(pixels)
		return
	}
	e.raw.WriteByte(byte(128 + len(colors)))
	e.raw.Write(palette)
	for pos := 0; pos < total; {
		index := indices[pos]
		run := 1
		for pos+run < total && indices[pos+run] == index && run < 4096 {
			run++
		}
		if run == 1 {
			e.raw.WriteByte(index)
		} else {
			e.raw.WriteByte(0x80 | index)
			writeRunLength(&e.raw, run-1)
		}
		pos += run
	}
}

func writeRunLength(buf *bytes.Buffer, value int) {
	for value >= 255 {
		buf.WriteByte(255)
		value -= 255
	}
	buf.WriteByte(byte(value))
}

// Compress compresses one rectangle's raw ZRLE bytes with a zlib sync flush and
// returns the compressed payload for that rectangle. The connection-wide stream
// state is retained across calls.
func (e *Encoder) Compress(raw []byte) ([]byte, error) {
	e.compressed.Reset()
	if len(raw) > 0 {
		if _, err := e.zlibWriter.Write(raw); err != nil {
			return nil, err
		}
	}
	if err := e.zlibWriter.Flush(); err != nil {
		return nil, err
	}
	result := append([]byte(nil), e.compressed.Bytes()...)
	return result, nil
}

// Close flushes and closes the underlying zlib stream.
func (e *Encoder) Close() error {
	if e.zlibWriter == nil {
		return nil
	}
	err := e.zlibWriter.Close()
	e.zlibWriter = nil
	return err
}
