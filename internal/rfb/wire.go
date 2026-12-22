package rfb

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
)

const (
	EncodingRaw           = 0
	EncodingCopyRect      = 1
	EncodingRRE           = 2
	EncodingHextile       = 5
	EncodingZRLE          = 16
	EncodingDesktopSize   = -223
	EncodingLastRect      = -224
	EncodingCursor        = -239
	EncodingClipboardUtf8 = -31001
)

const (
	securityNone     = 1
	securityVNCAuth  = 2
	securityVeNCrypt = 19
)

const (
	veNCryptX509None  uint32 = 260
	veNCryptX509Vnc   uint32 = 261
	veNCryptX509Plain uint32 = 262
)

const (
	maxClipboardBytes = 1024 * 1024
	maxReasonBytes    = 65536
	rfbMaxDimension   = 16384
	rfbMaxPixels      = 80_000_000
)

type wireReader struct {
	r         *bufio.Reader
	bytesRead atomic.Int64
}

func newWireReader(r io.Reader) *wireReader {
	return &wireReader{r: bufio.NewReaderSize(r, 65536)}
}

func (w *wireReader) readU8() (byte, error) {
	value, err := w.r.ReadByte()
	if err != nil {
		return 0, fmt.Errorf("read RFB byte: %w", err)
	}
	w.bytesRead.Add(1)
	return value, nil
}

func (w *wireReader) readU16() (int, error) {
	a, err := w.readU8()
	if err != nil {
		return 0, err
	}
	b, err := w.readU8()
	if err != nil {
		return 0, err
	}
	return int(a)<<8 | int(b), nil
}

func (w *wireReader) readU32() (uint32, error) {
	var buf [4]byte
	if err := w.readFull(buf[:]); err != nil {
		return 0, err
	}
	return uint32(buf[0])<<24 | uint32(buf[1])<<16 | uint32(buf[2])<<8 | uint32(buf[3]), nil
}

func (w *wireReader) readS32() (int32, error) {
	value, err := w.readU32()
	return int32(value), err
}

func (w *wireReader) readFull(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	n, err := io.ReadFull(w.r, p)
	w.bytesRead.Add(int64(n))
	if err != nil {
		return fmt.Errorf("read RFB payload: %w", err)
	}
	return nil
}

func (w *wireReader) readBytes(count int) ([]byte, error) {
	if count < 0 {
		return nil, errors.New("negative RFB byte count")
	}
	if count == 0 {
		return []byte{}, nil
	}
	buf := make([]byte, count)
	if err := w.readFull(buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func (w *wireReader) skip(count int) error {
	if count <= 0 {
		return nil
	}
	if count <= 64*1024 {
		var scratch [4096]byte
		for count > 0 {
			chunk := min(count, len(scratch))
			if err := w.readFull(scratch[:chunk]); err != nil {
				return err
			}
			count -= chunk
		}
		return nil
	}
	skipped, err := io.CopyN(io.Discard, w.r, int64(count))
	w.bytesRead.Add(skipped)
	if err != nil {
		return fmt.Errorf("skip RFB payload: %w", err)
	}
	return nil
}

// zrleSource adapts wireReader to zrle.DecoderSource.
type zrleSource struct {
	reader *wireReader
}

func (s zrleSource) ReadByte() (byte, error) {
	value, err := s.reader.readU8()
	if err != nil {
		return 0, err
	}
	return value, nil
}

func (s zrleSource) ReadFull(p []byte) error {
	return s.reader.readFull(p)
}

func (s zrleSource) Skip(count int) error {
	return s.reader.skip(count)
}

func putU16(buf []byte, value int) {
	buf[0] = byte(value >> 8)
	buf[1] = byte(value)
}

func encodingU32(value int32) uint32 { return uint32(value) }

func putU32(buf []byte, value uint32) {
	buf[0] = byte(value >> 24)
	buf[1] = byte(value >> 16)
	buf[2] = byte(value >> 8)
	buf[3] = byte(value)
}

func writeAll(w io.Writer, p []byte) error {
	for len(p) > 0 {
		n, err := w.Write(p)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		p = p[n:]
	}
	return nil
}

// latin1Bytes encodes a Go string as ISO-8859-1, replacing unsupported runes
// with '?' (matching .NET Encoding.GetEncoding(28591)).
func latin1Bytes(value string) []byte {
	result := make([]byte, 0, len(value))
	for _, r := range value {
		if r > 0xFF {
			result = append(result, '?')
		} else {
			result = append(result, byte(r))
		}
	}
	return result
}

func decodeLatin1(data []byte) string {
	runes := make([]rune, len(data))
	for i, b := range data {
		runes[i] = rune(b)
	}
	return string(runes)
}
