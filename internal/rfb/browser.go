package rfb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"time"

	"github.com/bangsmackpow/govnc/internal/browserwire"
	"github.com/bangsmackpow/govnc/internal/zrle"
)

const (
	browserDefaultPollInterval = 40 * time.Millisecond
	browserHelloTimeout        = 10 * time.Second
	browserMaxCursorDimension  = 256
	browserMaxCursorPixels     = 256 * 256
)

const (
	browserEncodingRaw  byte = 0
	browserEncodingZRLE byte = 1
)

// securityBrowserGCM is the vendor-specific RFB security type (advertised in
// addition to VeNCrypt when a browser key is configured) that selects the
// encrypted browser transport after the normal RFB version/security prelude.
const securityBrowserGCM = 129

// splitReadWrite lets the browser session continue reading from the existing
// buffered RFB wire reader while writing directly to the underlying stream.
type splitReadWrite struct {
	reader io.Reader
	writer io.Writer
	closer io.Closer
}

func (s *splitReadWrite) Read(p []byte) (int, error)  { return s.reader.Read(p) }
func (s *splitReadWrite) Write(p []byte) (int, error) { return s.writer.Write(p) }
func (s *splitReadWrite) Close() error                { return s.closer.Close() }

type browserHelloMessage struct {
	Type         string          `json:"type"`
	Version      int             `json:"version"`
	Width        int             `json:"width"`
	Height       int             `json:"height"`
	DesktopName  string          `json:"desktopName"`
	Capabilities map[string]bool `json:"capabilities"`
}

type browserClientHelloMessage struct {
	Type      string   `json:"type"`
	Version   int      `json:"version"`
	Encodings []string `json:"encodings"`
}

type browserReadResult struct {
	message []byte
	err     error
}

// ServeBrowser reads the plaintext browser preamble then runs the
// application-layer encrypted browser viewer transport over stream. It is
// used by tests and callers that have already selected browser mode; the main
// Serve path selects it through the RFB security type negotiation instead.
func ServeBrowser(ctx context.Context, stream io.ReadWriteCloser, opts ServerOptions, key []byte) error {
	if len(key) != browserwire.KeySize {
		return errors.New("GoVNC browser mode requires a 32-byte session key")
	}
	var preamble [len(browserwire.Preamble)]byte
	if _, err := io.ReadFull(stream, preamble[:]); err != nil {
		return fmt.Errorf("read browser preamble: %w", err)
	}
	if string(preamble[:]) != browserwire.Preamble {
		return &ProtocolError{"client did not send the GoVNC browser preamble"}
	}
	return serveBrowserSession(ctx, stream, opts, key)
}

// serveBrowserSession runs the encrypted browser protocol after the browser
// preamble has been consumed.
func serveBrowserSession(ctx context.Context, stream io.ReadWriteCloser, opts ServerOptions, key []byte) error {
	if len(key) != browserwire.KeySize {
		return errors.New("GoVNC browser mode requires a 32-byte session key")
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
	pollInterval := opts.PollInterval
	if pollInterval <= 0 {
		pollInterval = browserDefaultPollInterval
	}
	if pollInterval < 10*time.Millisecond {
		pollInterval = 10 * time.Millisecond
	}

	conn, err := browserwire.NewConn(key, browserwire.SenderServer, stream, stream)
	if err != nil {
		return err
	}
	initial := opts.InitialFrame
	if initial == nil {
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

	name := opts.DesktopName
	if name == "" {
		name = "OpenRMM Remote"
	}
	hello, err := json.Marshal(browserHelloMessage{
		Type:        "hello",
		Version:     browserwire.ProtocolVersion,
		Width:       width,
		Height:      height,
		DesktopName: name,
		Capabilities: map[string]bool{
			"zrle":         true,
			"raw":          true,
			"cursor":       opts.Cursor != nil,
			"clipboard":    opts.ServerClipboard != nil || opts.OnClipboard != nil,
			"ping":         true,
			"requestFull":  true,
			"pointer":      opts.OnPointer != nil,
			"key":          opts.OnKey != nil,
			"multiMonitor": false,
		},
	})
	if err != nil {
		return err
	}
	if err := writeBrowserMessage(conn, browserwire.MsgServerHello, hello); err != nil {
		return nil
	}

	results := make(chan browserReadResult, 32)
	go func() {
		for {
			message, readErr := conn.ReadMessage()
			results <- browserReadResult{message: message, err: readErr}
			if readErr != nil {
				return
			}
		}
	}()

	// The first decrypted message must be the browser client hello.
	helloDeadline := time.NewTimer(browserHelloTimeout)
	defer helloDeadline.Stop()
	var clientHello browserClientHelloMessage
	gotClientHello := false
	for !gotClientHello {
		select {
		case <-ctx.Done():
			return nil
		case <-helloDeadline.C:
			_ = writeBrowserEnd(conn, "Timed out waiting for browser client hello.")
			return errors.New("browser client hello timeout")
		case result := <-results:
			if result.err != nil {
				return nil
			}
			if len(result.message) == 0 || result.message[0] != browserwire.MsgClientHello {
				return &ProtocolError{"expected browser client hello"}
			}
			if err := json.Unmarshal(result.message[1:], &clientHello); err != nil {
				return &ProtocolError{"invalid browser client hello JSON"}
			}
			if clientHello.Version != browserwire.ProtocolVersion {
				return &ProtocolError{fmt.Sprintf("unsupported browser protocol version %d", clientHello.Version)}
			}
			gotClientHello = true
		}
	}
	useZRLE := true
	if len(clientHello.Encodings) > 0 {
		useZRLE = false
		for _, encoding := range clientHello.Encodings {
			if encoding == "zrle" {
				useZRLE = true
			}
		}
	}

	forceFull := true
	sentFrame := false
	lastFrame := image.NewRGBA(image.Rect(0, 0, width, height))
	lastCursorHash := [sha256.Size]byte{}
	haveCursor := false
	cursorVisible := false
	var encoder *zrle.Encoder
	defer func() {
		if encoder != nil {
			_ = encoder.Close()
		}
	}()

	sendCurrentFrame := func() error {
		current, captureErr := opts.Capture()
		if captureErr != nil || current == nil {
			return nil
		}
		if current.Bounds().Dx() != width || current.Bounds().Dy() != height {
			return nil
		}
		var rects []image.Rectangle
		if forceFull || !sentFrame {
			rects = []image.Rectangle{image.Rect(0, 0, width, height)}
		} else {
			rects = changedTiles(lastFrame, current, image.Rect(0, 0, width, height))
		}
		if len(rects) == 0 {
			return nil
		}
		if err := writeBrowserFramebuffer(conn, current, rects, useZRLE, &encoder); err != nil {
			return err
		}
		forceFull = false
		sentFrame = true
		copy(lastFrame.Pix, current.Pix)
		return nil
	}

	sendCursor := func() error {
		if opts.Cursor == nil {
			return nil
		}
		cursor := opts.Cursor()
		if cursor == nil {
			if cursorVisible {
				cursorVisible = false
				return writeBrowserCursor(conn, nil)
			}
			return nil
		}
		if cursor.Width == 0 || cursor.Height == 0 {
			if cursorVisible {
				cursorVisible = false
				return writeBrowserCursor(conn, nil)
			}
			return nil
		}
		hash := cursorHash(cursor)
		if haveCursor && hash == lastCursorHash {
			return nil
		}
		lastCursorHash = hash
		haveCursor = true
		cursorVisible = true
		return writeBrowserCursor(conn, cursor)
	}

	// Send the initial full frame and cursor immediately.
	if err := sendCurrentFrame(); err != nil {
		return nil
	}
	if err := sendCursor(); err != nil {
		return nil
	}

	clipboardCh := opts.ServerClipboard
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	lifetime := time.NewTimer(time.Duration(opts.MaxSeconds) * time.Second)
	defer lifetime.Stop()

	for {
		select {
		case <-ctx.Done():
			_ = writeBrowserEnd(conn, "Session ended.")
			return nil
		case <-lifetime.C:
			_ = writeBrowserEnd(conn, "Session expired.")
			return nil
		case result := <-results:
			if result.err != nil {
				// The viewer disconnected (or the relay ended the session).
				return nil
			}
			replies, handleErr := HandleBrowserClientMessage(result.message, opts, func() { forceFull = true })
			if handleErr != nil {
				_ = writeBrowserEnd(conn, handleErr.Error())
				return handleErr
			}
			for _, reply := range replies {
				if err := conn.WriteMessage(reply); err != nil {
					return nil
				}
			}
		case text, ok := <-clipboardCh:
			if !ok {
				clipboardCh = nil
				continue
			}
			if len(text) > maxClipboardBytes {
				text = text[:maxClipboardBytes]
			}
			if err := writeBrowserMessage(conn, browserwire.MsgClipboard, []byte(text)); err != nil {
				return nil
			}
		case <-ticker.C:
			if err := sendCurrentFrame(); err != nil {
				return nil
			}
			if err := sendCursor(); err != nil {
				return nil
			}
		}
	}
}

func writeBrowserMessage(conn *browserwire.Conn, messageType byte, payload []byte) error {
	message := make([]byte, 1+len(payload))
	message[0] = messageType
	copy(message[1:], payload)
	return conn.WriteMessage(message)
}

func writeBrowserEnd(conn *browserwire.Conn, reason string) error {
	if len(reason) > 500 {
		reason = reason[:500]
	}
	return writeBrowserMessage(conn, browserwire.MsgEnd, []byte(reason))
}

func writeBrowserFramebuffer(
	conn *browserwire.Conn,
	frame *image.RGBA,
	rects []image.Rectangle,
	useZRLE bool,
	encoder **zrle.Encoder,
) error {
	if len(rects) > 65535 {
		return errors.New("too many framebuffer rectangles")
	}
	var payload bytes.Buffer
	payload.WriteByte(browserwire.MsgFrameUpdate)
	var count [2]byte
	binary.BigEndian.PutUint16(count[:], uint16(len(rects)))
	payload.Write(count[:])
	for _, rect := range rects {
		var header [9]byte
		binary.BigEndian.PutUint16(header[0:2], uint16(rect.Min.X))
		binary.BigEndian.PutUint16(header[2:4], uint16(rect.Min.Y))
		binary.BigEndian.PutUint16(header[4:6], uint16(rect.Dx()))
		binary.BigEndian.PutUint16(header[6:8], uint16(rect.Dy()))
		if useZRLE {
			header[8] = browserEncodingZRLE
			payload.Write(header[:])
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
			binary.BigEndian.PutUint32(length[:], uint32(len(compressed)))
			payload.Write(length[:])
			payload.Write(compressed)
		} else {
			header[8] = browserEncodingRaw
			payload.Write(header[:])
			writeBrowserRawRectangle(&payload, frame, rect)
		}
	}
	return conn.WriteMessage(payload.Bytes())
}

func writeBrowserRawRectangle(out *bytes.Buffer, frame *image.RGBA, rect image.Rectangle) {
	row := make([]byte, rect.Dx()*4)
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := 0; x < rect.Dx(); x++ {
			offset := frame.PixOffset(rect.Min.X+x, y)
			dst := x * 4
			row[dst] = frame.Pix[offset]
			row[dst+1] = frame.Pix[offset+1]
			row[dst+2] = frame.Pix[offset+2]
			row[dst+3] = 255
		}
		out.Write(row)
	}
}

func writeBrowserCursor(conn *browserwire.Conn, cursor *CursorImage) error {
	var payload bytes.Buffer
	payload.WriteByte(browserwire.MsgCursorUpdate)
	if cursor == nil || cursor.Width <= 0 || cursor.Height <= 0 || cursor.Width > browserMaxCursorDimension || cursor.Height > browserMaxCursorDimension || cursor.Width*cursor.Height > browserMaxCursorPixels {
		var zero [8]byte
		payload.Write(zero[:])
		return conn.WriteMessage(payload.Bytes())
	}
	var header [8]byte
	binary.BigEndian.PutUint16(header[0:2], uint16(cursor.Width))
	binary.BigEndian.PutUint16(header[2:4], uint16(cursor.Height))
	binary.BigEndian.PutUint16(header[4:6], uint16(cursor.HotspotX))
	binary.BigEndian.PutUint16(header[6:8], uint16(cursor.HotspotY))
	payload.Write(header[:])
	if cursor.Image == nil {
		payload.Write(make([]byte, cursor.Width*cursor.Height*4))
		return conn.WriteMessage(payload.Bytes())
	}
	for y := 0; y < cursor.Height; y++ {
		for x := 0; x < cursor.Width; x++ {
			var pixel [4]byte
			if image.Pt(x, y).In(cursor.Image.Bounds()) {
				src := cursor.Image.PixOffset(x, y)
				pixel[0] = cursor.Image.Pix[src]
				pixel[1] = cursor.Image.Pix[src+1]
				pixel[2] = cursor.Image.Pix[src+2]
				if cursor.Image.Pix[src+3] != 0 {
					pixel[3] = 255
				}
			}
			payload.Write(pixel[:])
		}
	}
	return conn.WriteMessage(payload.Bytes())
}

// HandleBrowserClientMessage applies one decrypted browser input message.
// It returns the extra messages (for example a pong) the caller should send.
func HandleBrowserClientMessage(
	message []byte,
	opts ServerOptions,
	onRequestFull func(),
) ([][]byte, error) {
	if len(message) == 0 {
		return nil, &ProtocolError{"empty browser message"}
	}
	switch message[0] {
	case browserwire.MsgPointer:
		if len(message) < 6 {
			return nil, &ProtocolError{"browser pointer message is too short"}
		}
		x := int(binary.BigEndian.Uint16(message[2:4]))
		y := int(binary.BigEndian.Uint16(message[4:6]))
		if opts.OnPointer != nil {
			opts.OnPointer(message[1], x, y)
		}
	case browserwire.MsgKey:
		if len(message) < 6 {
			return nil, &ProtocolError{"browser key message is too short"}
		}
		keysym := binary.BigEndian.Uint32(message[1:5])
		if opts.OnKey != nil {
			opts.OnKey(keysym, message[5] != 0)
		}
	case browserwire.MsgClientClipboard:
		if len(message)-1 > maxClipboardBytes {
			return nil, &ProtocolError{"browser clipboard text is too large"}
		}
		text := string(message[1:])
		if text != "" && opts.OnClipboard != nil {
			opts.OnClipboard(text)
		}
	case browserwire.MsgRequestFull:
		if onRequestFull != nil {
			onRequestFull()
		}
	case browserwire.MsgPing:
		pong := make([]byte, 1+len(message)-1)
		pong[0] = browserwire.MsgPong
		copy(pong[1:], message[1:])
		return [][]byte{pong}, nil
	case browserwire.MsgClientHello:
		return nil, nil
	default:
		return nil, &ProtocolError{fmt.Sprintf("unsupported browser message type %d", message[0])}
	}
	return nil, nil
}
