package rfb

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/bangsmackpow/govnc/internal/browserwire"
	"github.com/bangsmackpow/govnc/internal/zrle"
)

func browserTestKey() []byte {
	key := make([]byte, browserwire.KeySize)
	for i := range key {
		key[i] = byte(i*7 + 3)
	}
	return key
}

func browserTestFrame(width, height int, r, g, b byte) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			offset := img.PixOffset(x, y)
			img.Pix[offset] = r
			img.Pix[offset+1] = g
			img.Pix[offset+2] = b
			img.Pix[offset+3] = 255
		}
	}
	return img
}

func readBrowserClientMessage(t *testing.T, conn *browserwire.Conn, pipe net.Conn) []byte {
	t.Helper()
	if err := pipe.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	message, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	_ = pipe.SetReadDeadline(time.Time{})
	return message
}

func decodeBrowserFrameUpdate(t *testing.T, message []byte, img *image.RGBA, decoder *zrle.ZlibStreamDecoder) int {
	t.Helper()
	if len(message) < 3 || message[0] != browserwire.MsgFrameUpdate {
		t.Fatalf("expected frame update, got %v", message[:min(len(message), 8)])
	}
	count := int(binary.BigEndian.Uint16(message[1:3]))
	offset := 3
	for i := 0; i < count; i++ {
		if offset+9 > len(message) {
			t.Fatalf("truncated rect header at %d", offset)
		}
		x := int(binary.BigEndian.Uint16(message[offset : offset+2]))
		y := int(binary.BigEndian.Uint16(message[offset+2 : offset+4]))
		w := int(binary.BigEndian.Uint16(message[offset+4 : offset+6]))
		h := int(binary.BigEndian.Uint16(message[offset+6 : offset+8]))
		encoding := message[offset+8]
		offset += 9
		switch encoding {
		case browserEncodingZRLE:
			if offset+4 > len(message) {
				t.Fatalf("truncated ZRLE length")
			}
			length := int(binary.BigEndian.Uint32(message[offset : offset+4]))
			offset += 4
			if offset+length > len(message) {
				t.Fatalf("truncated ZRLE payload")
			}
			if err := decoder.Feed(message[offset : offset+length]); err != nil {
				t.Fatalf("ZRLE feed: %v", err)
			}
			if err := zrle.DecodeRectangle(img, x, y, w, h, decoder); err != nil {
				t.Fatalf("ZRLE decode: %v", err)
			}
			offset += length
		case browserEncodingRaw:
			need := w * h * 4
			if offset+need > len(message) {
				t.Fatalf("truncated raw rectangle")
			}
			for py := 0; py < h; py++ {
				for px := 0; px < w; px++ {
					src := offset + (py*w+px)*4
					dst := img.PixOffset(x+px, y+py)
					copy(img.Pix[dst:dst+4], message[src:src+4])
				}
			}
			offset += need
		default:
			t.Fatalf("unsupported encoding %d", encoding)
		}
	}
	if offset != len(message) {
		t.Fatalf("frame update has %d trailing bytes", len(message)-offset)
	}
	return count
}

func TestServeBrowserZRLECursorInputClipboardPingAndRefresh(t *testing.T) {
	key := browserTestKey()
	width, height := 24, 16
	var frameMu sync.Mutex
	frame := browserTestFrame(width, height, 10, 20, 30)
	cursor := &CursorImage{
		HotspotX: 1,
		HotspotY: 0,
		Width:    2,
		Height:   2,
		Image:    browserTestFrame(2, 2, 200, 100, 50),
	}
	clipboardCh := make(chan string, 4)
	pointerCh := make(chan [3]int, 8)
	keyCh := make(chan struct {
		keysym uint32
		down   bool
	}, 8)
	clientClipboard := make(chan string, 4)

	opts := ServerOptions{
		DesktopName:     "Browser Test",
		MaxSeconds:      30,
		PollInterval:    10 * time.Millisecond,
		Capture:         func() (*image.RGBA, error) { frameMu.Lock(); defer frameMu.Unlock(); return frame, nil },
		Cursor:          func() *CursorImage { return cursor },
		ServerClipboard: clipboardCh,
		OnPointer:       func(mask byte, x, y int) { pointerCh <- [3]int{int(mask), x, y} },
		OnKey: func(keysym uint32, down bool) {
			keyCh <- struct {
				keysym uint32
				down   bool
			}{keysym, down}
		},
		OnClipboard: func(text string) { clientClipboard <- text },
	}

	serverSide, clientSide := net.Pipe()
	defer clientSide.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- ServeBrowser(ctx, serverSide, opts, key) }()

	if _, err := clientSide.Write([]byte(browserwire.Preamble)); err != nil {
		t.Fatalf("write preamble: %v", err)
	}
	client, err := browserwire.NewConn(key, browserwire.SenderClient, clientSide, clientSide)
	if err != nil {
		t.Fatalf("NewConn: %v", err)
	}
	helloMsg := readBrowserClientMessage(t, client, clientSide)
	if helloMsg[0] != browserwire.MsgServerHello {
		t.Fatalf("first message type = %d", helloMsg[0])
	}
	var hello browserHelloMessage
	if err := json.Unmarshal(helloMsg[1:], &hello); err != nil {
		t.Fatalf("hello JSON: %v", err)
	}
	if hello.Version != 1 || hello.Width != width || hello.Height != height || hello.DesktopName != "Browser Test" {
		t.Fatalf("unexpected hello: %+v", hello)
	}
	for _, capability := range []string{"zrle", "raw", "cursor", "clipboard", "ping", "requestFull"} {
		if !hello.Capabilities[capability] {
			t.Fatalf("hello missing capability %q: %+v", capability, hello.Capabilities)
		}
	}
	if hello.Capabilities["multiMonitor"] {
		t.Fatalf("multiMonitor should not be advertised yet")
	}

	clientHello, _ := json.Marshal(browserClientHelloMessage{Type: "client_hello", Version: 1, Encodings: []string{"zrle", "raw"}})
	if err := client.WriteMessage(append([]byte{browserwire.MsgClientHello}, clientHello...)); err != nil {
		t.Fatalf("send client hello: %v", err)
	}

	img := image.NewRGBA(image.Rect(0, 0, width, height))
	zrleDecoder := zrle.NewZlibStreamDecoder()
	first := readBrowserClientMessage(t, client, clientSide)
	if count := decodeBrowserFrameUpdate(t, first, img, zrleDecoder); count != 1 {
		t.Fatalf("initial frame rects = %d", count)
	}
	for _, point := range [][2]int{{0, 0}, {width - 1, 0}, {5, 7}, {width - 1, height - 1}} {
		offset := img.PixOffset(point[0], point[1])
		if img.Pix[offset] != 10 || img.Pix[offset+1] != 20 || img.Pix[offset+2] != 30 || img.Pix[offset+3] != 255 {
			t.Fatalf("pixel %v = %v, want RGBA(10,20,30,255)", point, img.Pix[offset:offset+4])
		}
	}

	// The cursor update follows the initial frame.
	cursorMsg := readBrowserClientMessage(t, client, clientSide)
	if cursorMsg[0] != browserwire.MsgCursorUpdate {
		t.Fatalf("expected cursor update, got type %d", cursorMsg[0])
	}
	if len(cursorMsg) != 9+2*2*4 {
		t.Fatalf("cursor message length = %d", len(cursorMsg))
	}
	cw := int(binary.BigEndian.Uint16(cursorMsg[1:3]))
	ch := int(binary.BigEndian.Uint16(cursorMsg[3:5]))
	chx := int(binary.BigEndian.Uint16(cursorMsg[5:7]))
	chy := int(binary.BigEndian.Uint16(cursorMsg[7:9]))
	if cw != 2 || ch != 2 || chx != 1 || chy != 0 {
		t.Fatalf("cursor header = %dx%d hotspot %d,%d", cw, ch, chx, chy)
	}
	if got := cursorMsg[9:13]; got[0] != 200 || got[1] != 100 || got[2] != 50 || got[3] != 255 {
		t.Fatalf("cursor pixel = %v", got)
	}

	// Input events reach backend callbacks.
	if err := client.WriteMessage([]byte{browserwire.MsgPointer, 1, 0, 5, 0, 4}); err != nil {
		t.Fatalf("pointer: %v", err)
	}
	select {
	case got := <-pointerCh:
		if got != [3]int{1, 5, 4} {
			t.Fatalf("pointer callback = %v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pointer callback not invoked")
	}
	if err := client.WriteMessage([]byte{browserwire.MsgKey, 0, 0, 0, 0x61, 1}); err != nil {
		t.Fatalf("key: %v", err)
	}
	select {
	case got := <-keyCh:
		if got.keysym != 0x61 || !got.down {
			t.Fatalf("key callback = %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("key callback not invoked")
	}
	if err := client.WriteMessage(append([]byte{browserwire.MsgClientClipboard}, []byte("pasted text")...)); err != nil {
		t.Fatalf("clipboard: %v", err)
	}
	select {
	case text := <-clientClipboard:
		if text != "pasted text" {
			t.Fatalf("clipboard callback = %q", text)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("clipboard callback not invoked")
	}

	// Server clipboard and ping/pong.
	clipboardCh <- "from server"
	clipMsg := readBrowserClientMessage(t, client, clientSide)
	if clipMsg[0] != browserwire.MsgClipboard || string(clipMsg[1:]) != "from server" {
		t.Fatalf("server clipboard = %v", clipMsg)
	}
	if err := client.WriteMessage(append([]byte{browserwire.MsgPing}, []byte("1234")...)); err != nil {
		t.Fatalf("ping: %v", err)
	}
	pong := readBrowserClientMessage(t, client, clientSide)
	if pong[0] != browserwire.MsgPong || string(pong[1:]) != "1234" {
		t.Fatalf("pong = %v", pong)
	}

	// Frame damage triggers an incremental update of the changed tile.
	frameMu.Lock()
	frame = browserTestFrame(width, height, 11, 21, 31)
	frameMu.Unlock()
	_ = client.WriteMessage([]byte{browserwire.MsgRequestFull})
	updated := readBrowserClientMessage(t, client, clientSide)
	decodeBrowserFrameUpdate(t, updated, img, zrleDecoder)
	offset := img.PixOffset(0, 0)
	if img.Pix[offset] != 11 || img.Pix[offset+1] != 21 || img.Pix[offset+2] != 31 {
		t.Fatalf("updated pixel = %v", img.Pix[offset:offset+4])
	}

	cancel()
	_ = clientSide.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ServeBrowser returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ServeBrowser did not exit after cancel")
	}
}

func TestServeBrowserRawEncodingFallback(t *testing.T) {
	key := browserTestKey()
	width, height := 4, 3
	frame := browserTestFrame(width, height, 1, 2, 3)
	opts := ServerOptions{
		DesktopName:  "Raw Test",
		MaxSeconds:   30,
		PollInterval: 10 * time.Millisecond,
		Capture:      func() (*image.RGBA, error) { return frame, nil },
	}
	serverSide, clientSide := net.Pipe()
	defer clientSide.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- ServeBrowser(ctx, serverSide, opts, key) }()
	if _, err := clientSide.Write([]byte(browserwire.Preamble)); err != nil {
		t.Fatalf("write preamble: %v", err)
	}
	client, _ := browserwire.NewConn(key, browserwire.SenderClient, clientSide, clientSide)
	if msg := readBrowserClientMessage(t, client, clientSide); msg[0] != browserwire.MsgServerHello {
		t.Fatalf("hello type = %d", msg[0])
	}
	clientHello, _ := json.Marshal(browserClientHelloMessage{Type: "client_hello", Version: 1, Encodings: []string{"raw"}})
	if err := client.WriteMessage(append([]byte{browserwire.MsgClientHello}, clientHello...)); err != nil {
		t.Fatalf("client hello: %v", err)
	}
	update := readBrowserClientMessage(t, client, clientSide)
	if update[0] != browserwire.MsgFrameUpdate {
		t.Fatalf("expected frame update, got %d", update[0])
	}
	if update[11] != browserEncodingRaw {
		// layout: [type][count u16][x u16][y u16][w u16][h u16][encoding]
		t.Fatalf("encoding = %d, want raw", update[11])
	}
	// [type=1][count=2][header=9][pixels=4*3*4]
	if len(update) != 1+2+9+width*height*4 {
		t.Fatalf("raw update length = %d", len(update))
	}
	pixels := update[12:]
	if pixels[0] != 1 || pixels[1] != 2 || pixels[2] != 3 || pixels[3] != 255 {
		t.Fatalf("raw pixel = %v", pixels[:4])
	}
	cancel()
	_ = clientSide.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ServeBrowser: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ServeBrowser did not exit")
	}
}

func TestServeNegotiatesBrowserSecurityTypeAndServesFrames(t *testing.T) {
	key := browserTestKey()
	width, height := 8, 4
	frame := browserTestFrame(width, height, 9, 8, 7)
	cert, _, err := GenerateEphemeralCertificate()
	if err != nil {
		t.Fatalf("GenerateEphemeralCertificate: %v", err)
	}
	opts := ServerOptions{
		DesktopName:  "Negotiated Browser",
		MaxSeconds:   10,
		PollInterval: 10 * time.Millisecond,
		Certificate:  cert,
		Capture:      func() (*image.RGBA, error) { return frame, nil },
		BrowserKey:   key,
	}
	serverSide, clientSide := net.Pipe()
	defer clientSide.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, serverSide, opts) }()

	_ = clientSide.SetDeadline(time.Now().Add(3 * time.Second))
	banner := make([]byte, 12)
	if _, err := io.ReadFull(clientSide, banner); err != nil {
		t.Fatalf("read banner: %v", err)
	}
	if string(banner) != "RFB 003.008\n" {
		t.Fatalf("banner = %q", banner)
	}
	if _, err := clientSide.Write([]byte("RFB 003.008\n")); err != nil {
		t.Fatalf("write version: %v", err)
	}
	security := make([]byte, 3)
	if _, err := io.ReadFull(clientSide, security); err != nil {
		t.Fatalf("read security types: %v", err)
	}
	if security[0] != 2 || security[1] != securityVeNCrypt || security[2] != securityBrowserGCM {
		t.Fatalf("security types = %v, want [2 19 129]", security)
	}
	if _, err := clientSide.Write([]byte{securityBrowserGCM}); err != nil {
		t.Fatalf("select browser security: %v", err)
	}
	if _, err := clientSide.Write([]byte(browserwire.Preamble)); err != nil {
		t.Fatalf("write preamble: %v", err)
	}
	clientConn, err := browserwire.NewConn(key, browserwire.SenderClient, clientSide, clientSide)
	if err != nil {
		t.Fatalf("NewConn: %v", err)
	}
	if err := clientSide.SetDeadline(time.Time{}); err != nil {
		t.Fatalf("clear deadline: %v", err)
	}
	helloMsg := readBrowserClientMessage(t, clientConn, clientSide)
	if helloMsg[0] != browserwire.MsgServerHello {
		t.Fatalf("first encrypted message type = %d", helloMsg[0])
	}
	var parsed browserHelloMessage
	if err := json.Unmarshal(helloMsg[1:], &parsed); err != nil {
		t.Fatalf("parse hello: %v", err)
	}
	if parsed.Width != width || parsed.Height != height || parsed.DesktopName != "Negotiated Browser" {
		t.Fatalf("hello = %+v", parsed)
	}
	clientHello, _ := json.Marshal(browserClientHelloMessage{Type: "client_hello", Version: 1, Encodings: []string{"raw"}})
	if err := clientConn.WriteMessage(append([]byte{browserwire.MsgClientHello}, clientHello...)); err != nil {
		t.Fatalf("send client hello: %v", err)
	}
	update := readBrowserClientMessage(t, clientConn, clientSide)
	if update[0] != browserwire.MsgFrameUpdate || update[11] != browserEncodingRaw {
		t.Fatalf("unexpected frame update header: %v", update[:min(len(update), 12)])
	}
	if update[12] != 9 || update[13] != 8 || update[14] != 7 || update[15] != 255 {
		t.Fatalf("first pixel = %v", update[12:16])
	}

	_ = clientSide.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Serve did not exit after client close")
	}
}
