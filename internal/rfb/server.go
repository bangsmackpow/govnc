package rfb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"image"
	"io"
	"sync"
	"time"

	"github.com/bangsmackpow/govnc/internal/browserwire"
	"github.com/bangsmackpow/govnc/internal/zrle"
)

const serverTileSize = 64

// ServerOptions configures Serve. Capture is required and must return a frame
// whose bounds match the initial frame size.
type ServerOptions struct {
	DesktopName     string
	MaxSeconds      int
	Certificate     tls.Certificate
	Capture         func() (*image.RGBA, error)
	Cursor          func() *CursorImage
	ServerClipboard <-chan string
	OnClipboard     func(string)
	OnKey           func(keysym uint32, down bool)
	OnPointer       func(mask byte, x, y int)
	PollInterval    time.Duration
	InitialFrame    *image.RGBA
	// BrowserKey enables the encrypted browser viewer transport alongside the
	// native VeNCrypt/TLS path. Must be nil or a 32-byte session key.
	BrowserKey []byte
}

type clientRequest struct {
	seq        uint64
	full       bool
	x, y, w, h int
}

type serverState struct {
	mu               sync.Mutex
	selectedEncoding int32
	utf8Clipboard    bool
	cursorSupported  bool
	utf8AckSent      bool
	request          clientRequest
	requestSignal    chan struct{}
	sentFrame        bool
	done             chan struct{}
	doneOnce         sync.Once
}

func newServerState() *serverState {
	return &serverState{
		selectedEncoding: EncodingRaw,
		requestSignal:    make(chan struct{}, 1),
		done:             make(chan struct{}),
	}
}

func (s *serverState) markDone() {
	s.doneOnce.Do(func() { close(s.done) })
}

// Serve performs the RFB 3.8 + VeNCrypt X509None handshake and runs the
// headless server until the viewer disconnects, ctx is canceled, or the session
// lifetime expires. It never opens a listening socket.
func Serve(ctx context.Context, stream io.ReadWriteCloser, opts ServerOptions) error {
	if len(opts.Certificate.Certificate) == 0 {
		return errors.New("GoVNC server requires a TLS certificate")
	}
	if opts.Capture == nil {
		return errors.New("GoVNC server requires a frame capture callback")
	}
	if opts.MaxSeconds <= 0 {
		opts.MaxSeconds = 1800
	}
	if opts.MaxSeconds > 3600 {
		opts.MaxSeconds = 3600
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = 25 * time.Millisecond
	}
	initial := opts.InitialFrame
	if initial == nil {
		var err error
		initial, err = opts.Capture()
		if err != nil {
			return fmt.Errorf("initial frame capture: %w", err)
		}
	}
	if initial == nil {
		return errors.New("initial frame capture returned nil")
	}
	width, height := initial.Bounds().Dx(), initial.Bounds().Dy()
	if err := validateDimensions(width, height); err != nil {
		return err
	}

	raw := &streamNetConn{stream: stream}
	reader := newWireReader(raw)
	writer := io.Writer(raw)

	if err := writeAll(writer, []byte("RFB 003.008\n")); err != nil {
		return err
	}
	greeting, err := reader.readBytes(12)
	if err != nil {
		return err
	}
	version := string(greeting)
	if len(version) != 12 || version[:8] != "RFB 003." || version[11] != '\n' {
		return &ProtocolError{"client sent an unsupported RFB version: " + version}
	}
	if version != "RFB 003.008\n" {
		return &ProtocolError{"GoVNC server requires RFB 3.8 with VeNCrypt TLS"}
	}
	if len(opts.BrowserKey) == browserwire.KeySize {
		// Advertise VeNCrypt first and the browser transport second so native
		// viewers keep selecting VeNCrypt unchanged.
		if err := writeAll(writer, []byte{2, securityVeNCrypt, securityBrowserGCM}); err != nil {
			return err
		}
	} else {
		if err := writeAll(writer, []byte{1, securityVeNCrypt}); err != nil {
			return err
		}
	}
	chosen, err := reader.readU8()
	if err != nil {
		return err
	}
	if chosen == securityBrowserGCM {
		if len(opts.BrowserKey) != browserwire.KeySize {
			return &ProtocolError{"client selected browser security but browser mode is not enabled"}
		}
		preamble, preambleErr := reader.readBytes(len(browserwire.Preamble))
		if preambleErr != nil {
			return preambleErr
		}
		if string(preamble) != browserwire.Preamble {
			return &ProtocolError{"client did not send the GoVNC browser preamble"}
		}
		browserOpts := opts
		browserOpts.InitialFrame = initial
		return serveBrowserSession(
			ctx,
			&splitReadWrite{reader: reader.r, writer: stream, closer: stream},
			browserOpts,
			opts.BrowserKey,
		)
	}
	if chosen != securityVeNCrypt {
		return &ProtocolError{"client did not select VeNCrypt security"}
	}
	if err := writeAll(writer, []byte{0, 2}); err != nil {
		return err
	}
	clientVersion, err := reader.readBytes(2)
	if err != nil {
		return err
	}
	if clientVersion[0] != 0 || clientVersion[1] < 2 {
		return &ProtocolError{"client rejected VeNCrypt 0.2"}
	}
	if err := writeAll(writer, []byte{0, 1}); err != nil {
		return err
	}
	var subtype [4]byte
	putU32(subtype[:], veNCryptX509None)
	if err := writeAll(writer, subtype[:]); err != nil {
		return err
	}
	selectedBytes, err := reader.readBytes(4)
	if err != nil {
		return err
	}
	selected := uint32(selectedBytes[0])<<24 | uint32(selectedBytes[1])<<16 | uint32(selectedBytes[2])<<8 | uint32(selectedBytes[3])
	if selected != veNCryptX509None {
		return &ProtocolError{fmt.Sprintf("client selected unsupported VeNCrypt subtype %d", selected)}
	}
	if err := writeAll(writer, []byte{1}); err != nil {
		return err
	}

	tlsConn := tls.Server(&streamNetConn{stream: stream}, serverTLSConfig(opts.Certificate))
	handshakeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	err = tlsConn.HandshakeContext(handshakeCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("TLS handshake: %w", err)
	}
	conn := tlsConn
	defer conn.Close()
	reader = newWireReader(conn)
	writer = conn
	var securityOK [4]byte
	if err := writeAll(writer, securityOK[:]); err != nil {
		return err
	}
	if _, err := reader.readU8(); err != nil { // ClientInit shared flag
		return err
	}
	name := opts.DesktopName
	if name == "" {
		name = "OpenRMM Remote"
	}
	initMessage := make([]byte, 24+len(name))
	putU16(initMessage[0:2], width)
	putU16(initMessage[2:4], height)
	initMessage[4] = 32
	initMessage[5] = 24
	initMessage[6] = 0
	initMessage[7] = 1
	putU16(initMessage[8:10], 255)
	putU16(initMessage[10:12], 255)
	putU16(initMessage[12:14], 255)
	initMessage[14] = 16
	initMessage[15] = 8
	initMessage[16] = 0
	putU32(initMessage[20:24], uint32(len(name)))
	copy(initMessage[24:], []byte(name))
	if err := writeAll(writer, initMessage); err != nil {
		return err
	}

	state := newServerState()
	var writeMu sync.Mutex
	writeLocked := func(p []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return writeAll(conn, p)
	}

	readerErr := make(chan error, 1)
	go func() {
		readerErr <- runServerReader(reader, state, opts, writeLocked)
		state.markDone()
	}()

	timer := time.NewTimer(time.Duration(opts.MaxSeconds) * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(opts.PollInterval)
	defer ticker.Stop()

	var encoder *zrle.Encoder
	defer func() {
		if encoder != nil {
			_ = encoder.Close()
		}
	}()
	lastFrame := image.NewRGBA(image.Rect(0, 0, width, height))
	copy(lastFrame.Pix, initial.Pix)
	lastCursorHash := [sha256.Size]byte{}
	haveCursor := false

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-state.done:
			select {
			case err := <-readerErr:
				if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) {
					return nil
				}
			default:
			}
			return nil
		case <-timer.C:
			return nil
		case text := <-opts.ServerClipboard:
			if err := sendServerClipboard(state, writeLocked, text); err != nil {
				return nil
			}
		case <-ticker.C:
			if err := maybeSendCursor(state, opts, writeLocked, &lastCursorHash, &haveCursor); err != nil {
				return nil
			}
			if err := processFramebufferRequest(state, opts, writeLocked, lastFrame, width, height, &encoder); err != nil {
				return nil
			}
		case <-state.requestSignal:
			if err := maybeSendCursor(state, opts, writeLocked, &lastCursorHash, &haveCursor); err != nil {
				return nil
			}
			if err := processFramebufferRequest(state, opts, writeLocked, lastFrame, width, height, &encoder); err != nil {
				return nil
			}
		}
	}
}

func runServerReader(
	reader *wireReader,
	state *serverState,
	opts ServerOptions,
	writeLocked func([]byte) error,
) error {
	for {
		messageType, err := reader.readU8()
		if err != nil {
			return err
		}
		switch messageType {
		case 0: // SetPixelFormat
			if err := reader.skip(19); err != nil {
				return err
			}
		case 2: // SetEncodings
			if err := reader.skip(1); err != nil {
				return err
			}
			count, err := reader.readU16()
			if err != nil {
				return err
			}
			if count > 4096 {
				return &ProtocolError{"client sent too many encodings"}
			}
			encodings, err := reader.readBytes(count * 4)
			if err != nil {
				return err
			}
			hasZRLE := false
			hasCursor := false
			hasUTF8 := false
			for i := 0; i < count; i++ {
				encoding := int32(uint32(encodings[i*4])<<24 | uint32(encodings[i*4+1])<<16 | uint32(encodings[i*4+2])<<8 | uint32(encodings[i*4+3]))
				switch encoding {
				case EncodingZRLE:
					hasZRLE = true
				case EncodingCursor:
					hasCursor = true
				case EncodingClipboardUtf8:
					hasUTF8 = true
				}
			}
			sendAck := false
			state.mu.Lock()
			if hasZRLE {
				state.selectedEncoding = EncodingZRLE
			} else {
				state.selectedEncoding = EncodingRaw
			}
			state.cursorSupported = hasCursor
			if hasUTF8 {
				state.utf8Clipboard = true
				if !state.utf8AckSent {
					state.utf8AckSent = true
					sendAck = true
				}
			}
			state.mu.Unlock()
			if sendAck {
				var ack [16]byte
				ack[0] = 0
				putU16(ack[2:4], 1)
				putU32(ack[12:16], encodingU32(EncodingClipboardUtf8))
				if err := writeLocked(ack[:]); err != nil {
					return err
				}
			}
		case 3: // FramebufferUpdateRequest
			body, err := reader.readBytes(9)
			if err != nil {
				return err
			}
			state.mu.Lock()
			state.request.seq++
			// RFB 3.8: the incremental flag is authoritative for every request.
			// If an incremental request replaces a pending full request, the
			// stale full flag must not keep forcing full-frame updates forever.
			state.request.full = body[0] == 0
			state.request.x = int(body[1])<<8 | int(body[2])
			state.request.y = int(body[3])<<8 | int(body[4])
			state.request.w = int(body[5])<<8 | int(body[6])
			state.request.h = int(body[7])<<8 | int(body[8])
			state.mu.Unlock()
			select {
			case state.requestSignal <- struct{}{}:
			default:
			}
		case 4: // KeyEvent
			body, err := reader.readBytes(7)
			if err != nil {
				return err
			}
			keysym := uint32(body[3])<<24 | uint32(body[4])<<16 | uint32(body[5])<<8 | uint32(body[6])
			if opts.OnKey != nil {
				opts.OnKey(keysym, body[0] != 0)
			}
		case 5: // PointerEvent
			body, err := reader.readBytes(5)
			if err != nil {
				return err
			}
			x := int(body[1])<<8 | int(body[2])
			y := int(body[3])<<8 | int(body[4])
			if opts.OnPointer != nil {
				opts.OnPointer(body[0], x, y)
			}
		case 6: // ClientCutText
			if err := reader.skip(3); err != nil {
				return err
			}
			length, err := reader.readU32()
			if err != nil {
				return err
			}
			if length > maxClipboardBytes {
				return &ProtocolError{"client clipboard text is too large"}
			}
			data, err := reader.readBytes(int(length))
			if err != nil {
				return err
			}
			state.mu.Lock()
			utf8 := state.utf8Clipboard
			state.mu.Unlock()
			text := decodeLatin1(data)
			if utf8 {
				text = string(data)
			}
			if text != "" && opts.OnClipboard != nil {
				opts.OnClipboard(text)
			}
		default:
			return &ProtocolError{fmt.Sprintf("unsupported RFB client message type %d", messageType)}
		}
	}
}

func processFramebufferRequest(
	state *serverState,
	opts ServerOptions,
	writeLocked func([]byte) error,
	lastFrame *image.RGBA,
	width, height int,
	encoder **zrle.Encoder,
) error {
	state.mu.Lock()
	request := state.request
	sentFrame := state.sentFrame
	state.mu.Unlock()
	if request.seq == 0 {
		return nil
	}
	current, err := opts.Capture()
	if err != nil || current == nil {
		return nil
	}
	if current.Bounds().Dx() != width || current.Bounds().Dy() != height {
		return nil
	}
	var rects []image.Rectangle
	if request.full || !sentFrame {
		// The first pixel update must always be a full frame, even if an
		// incremental request superseded the initial full request while a
		// cursor/UTF-8 pseudo-update was being acknowledged.
		rects = []image.Rectangle{image.Rect(0, 0, width, height)}
	} else {
		rects = changedTiles(lastFrame, current, image.Rect(request.x, request.y, request.x+request.w, request.y+request.h))
	}
	state.mu.Lock()
	if state.request.seq != request.seq {
		state.mu.Unlock()
		return nil // a newer request arrived while capturing
	}
	state.mu.Unlock()
	if len(rects) == 0 {
		// Keep the incremental request pending until something changes; RFB
		// servers are expected to wait for damage instead of busy-polling empty
		// updates.
		return nil
	}
	if err := writeFramebufferUpdate(state, writeLocked, current, rects, encoder); err != nil {
		return err
	}
	state.mu.Lock()
	state.sentFrame = true
	state.mu.Unlock()
	copy(lastFrame.Pix, current.Pix)
	clearRequestIfSequence(state, request.seq)
	return nil
}

func clearRequestIfSequence(state *serverState, seq uint64) {
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.request.seq == seq {
		state.request.seq = 0
		state.request.full = false
	}
}

func writeFramebufferUpdate(
	state *serverState,
	writeLocked func([]byte) error,
	frame *image.RGBA,
	rects []image.Rectangle,
	encoder **zrle.Encoder,
) error {
	state.mu.Lock()
	encoding := state.selectedEncoding
	state.mu.Unlock()
	var payload bytes.Buffer
	var header [4]byte
	header[0] = 0
	putU16(header[2:4], len(rects))
	payload.Write(header[:])

	for _, rect := range rects {
		var rectHeader [12]byte
		putU16(rectHeader[0:2], rect.Min.X)
		putU16(rectHeader[2:4], rect.Min.Y)
		putU16(rectHeader[4:6], rect.Dx())
		putU16(rectHeader[6:8], rect.Dy())
		putU32(rectHeader[8:12], uint32(encoding))
		payload.Write(rectHeader[:])
		if encoding == EncodingZRLE {
			if *encoder == nil {
				created, err := zrle.NewEncoder()
				if err != nil {
					return err
				}
				*encoder = created
			}
			raw := (*encoder).EncodeRaw(frame, rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy())
			compressed, err := (*encoder).Compress(raw)
			if err != nil {
				return err
			}
			var length [4]byte
			putU32(length[:], uint32(len(compressed)))
			payload.Write(length[:])
			payload.Write(compressed)
		} else {
			writeRawRectangle(&payload, frame, rect)
		}
	}
	return writeLocked(payload.Bytes())
}

func writeRawRectangle(out *bytes.Buffer, frame *image.RGBA, rect image.Rectangle) {
	var pixel [4]byte
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			offset := frame.PixOffset(x, y)
			pixel[0] = frame.Pix[offset+2] // B
			pixel[1] = frame.Pix[offset+1] // G
			pixel[2] = frame.Pix[offset]   // R
			pixel[3] = 0
			out.Write(pixel[:])
		}
	}
}

func changedTiles(previous, current *image.RGBA, region image.Rectangle) []image.Rectangle {
	bounds := current.Bounds()
	region = region.Intersect(bounds)
	if region.Empty() {
		return nil
	}
	var tiles []image.Rectangle
	for ty := region.Min.Y; ty < region.Max.Y; ty += serverTileSize {
		th := min(serverTileSize, region.Max.Y-ty)
		for tx := region.Min.X; tx < region.Max.X; tx += serverTileSize {
			tw := min(serverTileSize, region.Max.X-tx)
			changed := false
			for row := 0; row < th && !changed; row++ {
				prevStart := previous.PixOffset(tx, ty+row)
				curStart := current.PixOffset(tx, ty+row)
				if !bytes.Equal(previous.Pix[prevStart:prevStart+tw*4], current.Pix[curStart:curStart+tw*4]) {
					changed = true
				}
			}
			if changed {
				tiles = append(tiles, image.Rect(tx, ty, tx+tw, ty+th))
			}
		}
	}
	return tiles
}

func maybeSendCursor(
	state *serverState,
	opts ServerOptions,
	writeLocked func([]byte) error,
	lastHash *[sha256.Size]byte,
	haveLast *bool,
) error {
	if opts.Cursor == nil {
		return nil
	}
	state.mu.Lock()
	supported := state.cursorSupported
	state.mu.Unlock()
	if !supported {
		return nil
	}
	cursor := opts.Cursor()
	if cursor == nil {
		return nil
	}
	hash := cursorHash(cursor)
	if *haveLast && hash == *lastHash {
		return nil
	}
	*lastHash = hash
	*haveLast = true
	var payload bytes.Buffer
	var updateHeader [4]byte
	updateHeader[0] = 0
	putU16(updateHeader[2:4], 1)
	payload.Write(updateHeader[:])
	var rectHeader [12]byte
	putU16(rectHeader[0:2], cursor.HotspotX)
	putU16(rectHeader[2:4], cursor.HotspotY)
	putU16(rectHeader[4:6], cursor.Width)
	putU16(rectHeader[6:8], cursor.Height)
	putU32(rectHeader[8:12], encodingU32(EncodingCursor))
	payload.Write(rectHeader[:])
	if cursor.Width > 0 && cursor.Height > 0 && cursor.Image != nil {
		pixels := make([]byte, cursor.Width*cursor.Height*4)
		maskRowBytes := (cursor.Width + 7) / 8
		mask := make([]byte, maskRowBytes*cursor.Height)
		for y := 0; y < cursor.Height; y++ {
			for x := 0; x < cursor.Width; x++ {
				src := cursor.Image.PixOffset(x, y)
				dst := (y*cursor.Width + x) * 4
				pixels[dst] = cursor.Image.Pix[src+2]
				pixels[dst+1] = cursor.Image.Pix[src+1]
				pixels[dst+2] = cursor.Image.Pix[src]
				if cursor.Image.Pix[src+3] != 0 {
					mask[y*maskRowBytes+(x>>3)] |= 0x80 >> (uint(x) & 7)
				}
			}
		}
		payload.Write(pixels)
		payload.Write(mask)
	}
	return writeLocked(payload.Bytes())
}

func cursorHash(cursor *CursorImage) [sha256.Size]byte {
	h := sha256.New()
	var header [12]byte
	putU32(header[0:4], uint32(cursor.HotspotX))
	putU32(header[4:8], uint32(cursor.HotspotY))
	putU32(header[8:12], uint32(cursor.Width)<<16|uint32(cursor.Height))
	h.Write(header[:])
	if cursor.Image != nil {
		h.Write(cursor.Image.Pix)
	}
	var sum [sha256.Size]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

func sendServerClipboard(
	state *serverState,
	writeLocked func([]byte) error,
	text string,
) error {
	state.mu.Lock()
	utf8 := state.utf8Clipboard
	state.mu.Unlock()
	data := latin1Bytes(text)
	if utf8 {
		data = []byte(text)
	}
	if len(data) > maxClipboardBytes {
		return errors.New("server clipboard text is too large")
	}
	message := make([]byte, 8+len(data))
	message[0] = 3
	putU32(message[4:8], uint32(len(data)))
	copy(message[8:], data)
	return writeLocked(message)
}
