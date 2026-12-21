package zrle

import (
	"errors"
	"fmt"
)

const (
	deflateWindowSize = 32768
	deflateWindowMask = deflateWindowSize - 1
	maxMatchLength    = 258
)

var (
	lengthBase = [...]int{
		3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31,
		35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 258,
	}
	lengthExtra = [...]int{
		0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2,
		3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0,
	}
	distanceBase = [...]int{
		1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193,
		257, 385, 513, 769, 1025, 1537, 2049, 3073, 4097, 6145, 8193, 12289, 16385, 24577,
	}
	distanceExtra = [...]int{
		0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6,
		7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13,
	}
	codeLengthOrder = [...]int{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15}
)

// DeflateDecoder is an incremental raw DEFLATE (RFC 1951) decoder.
//
// ZRLE keeps one zlib/DEFLATE stream alive for the whole connection and
// sync-flushes between rectangles. Standard compress/flate treats temporary
// input exhaustion as blocking/EOF, so this decoder retains its bit buffer and
// 32 KiB LZ77 history between Feed calls and decodes only what the caller asks
// for. It is a direct port of the tested C# DeflateDecoder.
type DeflateDecoder struct {
	input    []byte
	inputPos int
	bitBuf   uint32
	bitCount int

	pending    [maxMatchLength]byte
	pendingPos int
	pendingLen int

	window        [deflateWindowSize]byte
	windowPos     int
	historyFilled int

	inBlock         bool
	blockFinal      bool
	streamEnded     bool
	blockType       int // 0 stored, 1 fixed Huffman, 2 dynamic Huffman
	storedRemaining int
	litTable        *huffmanTable
	distTable       *huffmanTable
	fixedLitTable   *huffmanTable
	fixedDistTable  *huffmanTable
}

func NewDeflateDecoder() *DeflateDecoder {
	litLengths := make([]int, 288)
	for i := 0; i < 144; i++ {
		litLengths[i] = 8
	}
	for i := 144; i < 256; i++ {
		litLengths[i] = 9
	}
	for i := 256; i < 280; i++ {
		litLengths[i] = 7
	}
	for i := 280; i < 288; i++ {
		litLengths[i] = 8
	}
	distLengths := make([]int, 32)
	for i := range distLengths {
		distLengths[i] = 5
	}
	fixedLit, _ := buildHuffman(litLengths, "fixed literal/length")
	fixedDist, _ := buildHuffman(distLengths, "fixed distance")
	return &DeflateDecoder{
		fixedLitTable:  fixedLit,
		fixedDistTable: fixedDist,
	}
}

// Feed appends raw DEFLATE bytes (with no zlib header/trailer).
func (d *DeflateDecoder) Feed(data []byte) {
	if len(data) == 0 || d.streamEnded {
		return
	}
	leftover := len(d.input) - d.inputPos
	merged := make([]byte, leftover+len(data))
	copy(merged, d.input[d.inputPos:])
	copy(merged[leftover:], data)
	d.input = merged
	d.inputPos = 0
}

var errDeflateUnexpectedEnd = errors.New("ZRLE compressed stream ended unexpectedly")

func (d *DeflateDecoder) ensureBits(count int) error {
	for d.bitCount < count {
		if d.inputPos >= len(d.input) {
			return errDeflateUnexpectedEnd
		}
		d.bitBuf |= uint32(d.input[d.inputPos]) << d.bitCount
		d.inputPos++
		d.bitCount += 8
	}
	return nil
}

func (d *DeflateDecoder) readBits(count int) (int, error) {
	if count == 0 {
		return 0, nil
	}
	if err := d.ensureBits(count); err != nil {
		return 0, err
	}
	value := int(d.bitBuf & ((1 << count) - 1))
	d.bitBuf >>= count
	d.bitCount -= count
	return value, nil
}

func (d *DeflateDecoder) alignToByte() {
	drop := d.bitCount & 7
	if drop != 0 {
		d.bitBuf >>= drop
		d.bitCount -= drop
	}
}

func (d *DeflateDecoder) decodeSymbol(table *huffmanTable) (int, error) {
	if table == nil || table.maxBits == 0 {
		return 0, errors.New("invalid Huffman table in ZRLE compressed stream")
	}
	if err := d.ensureBits(table.maxBits); err != nil {
		return 0, err
	}
	index := int(d.bitBuf & ((1 << table.maxBits) - 1))
	entry := table.entries[index]
	if entry < 0 {
		return 0, errors.New("invalid Huffman code in ZRLE compressed stream")
	}
	length := entry & 31
	d.bitBuf >>= length
	d.bitCount -= length
	return entry >> 5, nil
}

func (d *DeflateDecoder) emitByte(value byte) {
	d.window[d.windowPos] = value
	d.windowPos = (d.windowPos + 1) & deflateWindowMask
	if d.historyFilled < deflateWindowSize {
		d.historyFilled++
	}
	d.pending[d.pendingLen] = value
	d.pendingLen++
}

func (d *DeflateDecoder) decodeUnit() error {
	d.pendingPos = 0
	d.pendingLen = 0
	for d.pendingLen == 0 {
		if !d.inBlock {
			if d.streamEnded {
				return errDeflateUnexpectedEnd
			}
			if err := d.startBlock(); err != nil {
				return err
			}
			continue
		}
		if d.blockType == 0 {
			if d.storedRemaining <= 0 {
				d.inBlock = false
				continue
			}
			value, err := d.readBits(8)
			if err != nil {
				return err
			}
			d.storedRemaining--
			if d.storedRemaining == 0 {
				d.inBlock = false
				if d.blockFinal {
					d.streamEnded = true
				}
			}
			d.emitByte(byte(value))
			return nil
		}

		symbol, err := d.decodeSymbol(d.litTable)
		if err != nil {
			return err
		}
		if symbol < 256 {
			d.emitByte(byte(symbol))
			return nil
		}
		if symbol == 256 {
			d.inBlock = false
			if d.blockFinal {
				d.streamEnded = true
			}
			continue
		}
		if symbol > 285 {
			return errors.New("invalid length code in ZRLE compressed stream")
		}
		lengthIndex := symbol - 257
		extra, err := d.readBits(lengthExtra[lengthIndex])
		if err != nil {
			return err
		}
		matchLength := lengthBase[lengthIndex] + extra

		distSymbol, err := d.decodeSymbol(d.distTable)
		if err != nil {
			return err
		}
		if distSymbol > 29 {
			return errors.New("invalid distance code in ZRLE compressed stream")
		}
		distExtra, err := d.readBits(distanceExtra[distSymbol])
		if err != nil {
			return err
		}
		distance := distanceBase[distSymbol] + distExtra
		if distance > d.historyFilled {
			return errors.New("invalid back-reference distance in ZRLE compressed stream")
		}
		for i := 0; i < matchLength; i++ {
			value := d.window[(d.windowPos-distance)&deflateWindowMask]
			d.emitByte(value)
		}
		return nil
	}
	return nil
}

func (d *DeflateDecoder) startBlock() error {
	final, err := d.readBits(1)
	if err != nil {
		return err
	}
	blockType, err := d.readBits(2)
	if err != nil {
		return err
	}
	d.blockFinal = final != 0
	switch blockType {
	case 0:
		d.alignToByte()
		length, err := d.readBits(16)
		if err != nil {
			return err
		}
		inverse, err := d.readBits(16)
		if err != nil {
			return err
		}
		if (length ^ 0xFFFF) != inverse {
			return errors.New("invalid stored block length in ZRLE compressed stream")
		}
		d.blockType = 0
		d.storedRemaining = length
		d.inBlock = length > 0
		if length == 0 && d.blockFinal {
			d.streamEnded = true
		}
		return nil
	case 1:
		d.blockType = 1
		d.litTable = d.fixedLitTable
		d.distTable = d.fixedDistTable
		d.inBlock = true
		return nil
	case 2:
		if err := d.readDynamicTables(); err != nil {
			return err
		}
		d.blockType = 2
		d.inBlock = true
		return nil
	default:
		return errors.New("invalid block type in ZRLE compressed stream")
	}
}

func (d *DeflateDecoder) readDynamicTables() error {
	litCountBits, err := d.readBits(5)
	if err != nil {
		return err
	}
	distCountBits, err := d.readBits(5)
	if err != nil {
		return err
	}
	codeLengthCountBits, err := d.readBits(4)
	if err != nil {
		return err
	}
	literalCount := litCountBits + 257
	distanceCount := distCountBits + 1
	codeLengthCount := codeLengthCountBits + 4
	if literalCount > 286 || distanceCount > 32 {
		return errors.New("invalid dynamic Huffman header in ZRLE compressed stream")
	}
	codeLengthLengths := make([]int, 19)
	for i := 0; i < codeLengthCount; i++ {
		value, err := d.readBits(3)
		if err != nil {
			return err
		}
		codeLengthLengths[codeLengthOrder[i]] = value
	}
	codeLengthTable, err := buildHuffman(codeLengthLengths, "code-length")
	if err != nil {
		return err
	}
	total := literalCount + distanceCount
	lengths := make([]int, total)
	index := 0
	for index < total {
		symbol, err := d.decodeSymbol(codeLengthTable)
		if err != nil {
			return err
		}
		switch {
		case symbol < 16:
			lengths[index] = symbol
			index++
		case symbol == 16:
			if index == 0 {
				return errors.New("invalid code-length repeat in ZRLE compressed stream")
			}
			extra, err := d.readBits(2)
			if err != nil {
				return err
			}
			repeat := extra + 3
			if index+repeat > total {
				return errors.New("code-length repeat exceeds table size in ZRLE compressed stream")
			}
			previous := lengths[index-1]
			for i := 0; i < repeat; i++ {
				lengths[index] = previous
				index++
			}
		case symbol == 17:
			extra, err := d.readBits(3)
			if err != nil {
				return err
			}
			repeat := extra + 3
			if index+repeat > total {
				return errors.New("code-length repeat exceeds table size in ZRLE compressed stream")
			}
			index += repeat
		case symbol == 18:
			extra, err := d.readBits(7)
			if err != nil {
				return err
			}
			repeat := extra + 11
			if index+repeat > total {
				return errors.New("code-length repeat exceeds table size in ZRLE compressed stream")
			}
			index += repeat
		default:
			return errors.New("invalid code-length symbol in ZRLE compressed stream")
		}
	}
	literalLengths := lengths[:literalCount]
	distanceLengths := lengths[literalCount:]
	if literalLengths[256] == 0 {
		return errors.New("dynamic Huffman block in ZRLE stream has no end-of-block code")
	}
	d.litTable, err = buildHuffman(literalLengths, "literal/length")
	if err != nil {
		return err
	}
	d.distTable, err = buildHuffman(distanceLengths, "distance")
	return err
}

func (d *DeflateDecoder) ReadByte() (byte, error) {
	if d.pendingPos >= d.pendingLen {
		if err := d.decodeUnit(); err != nil {
			return 0, err
		}
	}
	value := d.pending[d.pendingPos]
	d.pendingPos++
	return value, nil
}

func (d *DeflateDecoder) Read(p []byte) (int, error) {
	read := 0
	for read < len(p) {
		if d.pendingPos >= d.pendingLen {
			if err := d.decodeUnit(); err != nil {
				return read, err
			}
		}
		available := d.pendingLen - d.pendingPos
		if available > len(p)-read {
			available = len(p) - read
		}
		copy(p[read:], d.pending[d.pendingPos:d.pendingPos+available])
		d.pendingPos += available
		read += available
	}
	return read, nil
}

func (d *DeflateDecoder) ReadFull(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	n, err := d.Read(p)
	if err != nil {
		return err
	}
	if n != len(p) {
		return fmt.Errorf("short read from ZRLE decoder: got %d of %d bytes", n, len(p))
	}
	return nil
}

func (d *DeflateDecoder) Skip(count int) error {
	for count > 0 {
		if d.pendingPos >= d.pendingLen {
			if err := d.decodeUnit(); err != nil {
				return err
			}
		}
		available := d.pendingLen - d.pendingPos
		if available > count {
			available = count
		}
		d.pendingPos += available
		count -= available
	}
	return nil
}

// ZlibStreamDecoder consumes the 2-byte zlib header on the first rectangle and
// then feeds the connection-wide raw DEFLATE stream to DeflateDecoder.
type ZlibStreamDecoder struct {
	inflater   *DeflateDecoder
	headerRead bool
}

func NewZlibStreamDecoder() *ZlibStreamDecoder {
	return &ZlibStreamDecoder{inflater: NewDeflateDecoder()}
}

func (z *ZlibStreamDecoder) Feed(data []byte) error {
	offset := 0
	count := len(data)
	if !z.headerRead {
		if count < 2 {
			return errors.New("invalid ZRLE zlib header")
		}
		cmf := int(data[0])
		flg := int(data[1])
		if cmf&0x0F != 8 || cmf>>4 > 7 || (cmf*256+flg)%31 != 0 {
			return errors.New("invalid ZRLE zlib header")
		}
		if flg&0x20 != 0 {
			return errors.New("ZRLE zlib stream requires a preset dictionary, which is not supported")
		}
		offset = 2
		count -= 2
		z.headerRead = true
	}
	if count > 0 {
		z.inflater.Feed(data[offset : offset+count])
	}
	return nil
}

func (z *ZlibStreamDecoder) ReadByte() (byte, error) {
	return z.inflater.ReadByte()
}

func (z *ZlibStreamDecoder) Read(p []byte) (int, error) {
	return z.inflater.Read(p)
}

func (z *ZlibStreamDecoder) ReadFull(p []byte) error {
	return z.inflater.ReadFull(p)
}

func (z *ZlibStreamDecoder) Skip(count int) error {
	return z.inflater.Skip(count)
}

type huffmanTable struct {
	maxBits int
	entries []int
}

func buildHuffman(lengths []int, name string) (*huffmanTable, error) {
	maxBits := 0
	for _, length := range lengths {
		if length < 0 || length > 15 {
			return nil, fmt.Errorf("invalid %s code length in ZRLE compressed stream", name)
		}
		if length > maxBits {
			maxBits = length
		}
	}
	if maxBits == 0 {
		return &huffmanTable{}, nil
	}
	counts := make([]int, maxBits+1)
	for _, length := range lengths {
		if length > 0 {
			counts[length]++
		}
	}
	left := 1
	for bits := 1; bits <= maxBits; bits++ {
		left <<= 1
		left -= counts[bits]
		if left < 0 {
			return nil, fmt.Errorf("over-subscribed %s Huffman tree in ZRLE compressed stream", name)
		}
	}
	nextCode := make([]int, maxBits+1)
	code := 0
	for bits := 1; bits <= maxBits; bits++ {
		code = (code + counts[bits-1]) << 1
		nextCode[bits] = code
	}
	size := 1 << maxBits
	entries := make([]int, size)
	for i := range entries {
		entries[i] = -1
	}
	for symbol, length := range lengths {
		if length == 0 {
			continue
		}
		canonical := nextCode[length]
		nextCode[length]++
		reversed := reverseBits(canonical, length)
		entry := (symbol << 5) | length
		step := 1 << length
		for index := reversed; index < size; index += step {
			entries[index] = entry
		}
	}
	return &huffmanTable{maxBits: maxBits, entries: entries}, nil
}

func reverseBits(value, count int) int {
	result := 0
	for i := 0; i < count; i++ {
		result = (result << 1) | (value & 1)
		value >>= 1
	}
	return result
}
