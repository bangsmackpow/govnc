package rfb

import (
	"context"
	"crypto/x509"
	"encoding/hex"
	"image"
	"image/color"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bangsmackpow/govnc/internal/zrle"
)

func TestVNCAuthKnownVector(t *testing.T) {
	challenge, _ := hex.DecodeString("0cfd6b8c5c04b3e50140b9de339e0ddb")
	response, err := VNCAuthResponse("browsers", challenge)
	if err != nil {
		t.Fatalf("VNCAuthResponse: %v", err)
	}
	if got := hex.EncodeToString(response); got != "44eefc4883bb95f1c082c3e298c36a4a" {
		t.Fatalf("response = %s", got)
	}
}

func makeFrame(width, height int, offset int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((x*9 + y*3 + offset) % 256),
				G: uint8((x + y*5 + offset*2) % 256),
				B: uint8((x*3 + y + offset*3) % 256),
				A: 255,
			})
		}
	}
	return img
}

func startTestServer(t *testing.T, opts ServerOptions) (host string, port int, fingerprint string, serveErr <-chan error, stop func()) {
	t.Helper()
	cert, fp, err := GenerateEphemeralCertificate()
	if err != nil {
		t.Fatalf("GenerateEphemeralCertificate: %v", err)
	}
	opts.Certificate = cert
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().(*net.TCPAddr)
	errCh := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			errCh <- err
			return
		}
		errCh <- Serve(ctx, conn, opts)
	}()
	stop = func() {
		cancel()
		_ = listener.Close()
	}
	return "127.0.0.1", addr.Port, fp, errCh, stop
}

func TestClientServerVeNCryptZRLEInputClipboardAndCursor(t *testing.T) {
	width, height := 130, 90
	frame := makeFrame(width, height, 0)
	var frameMu sync.Mutex
	capture := func() (*image.RGBA, error) {
		frameMu.Lock()
		defer frameMu.Unlock()
		out := image.NewRGBA(frame.Bounds())
		copy(out.Pix, frame.Pix)
		return out, nil
	}
	cursor := &CursorImage{HotspotX: 1, HotspotY: 1, Width: 4, Height: 4, Image: makeCursor()}
	serverClipboard := make(chan string, 1)
	keyEvents := make(chan string, 4)
	pointerEvents := make(chan string, 4)
	clientClipboard := make(chan string, 4)

	_, port, fingerprint, serveErr, stop := startTestServer(t, ServerOptions{
		DesktopName:     "OpenRMM Test",
		MaxSeconds:      30,
		Capture:         capture,
		Cursor:          func() *CursorImage { return cursor },
		ServerClipboard: serverClipboard,
		OnKey: func(keysym uint32, down bool) {
			keyEvents <- strconv.FormatUint(uint64(keysym), 10) + ":" + strconv.FormatBool(down)
		},
		OnPointer: func(mask byte, x, y int) {
			pointerEvents <- strconv.Itoa(int(mask)) + ":" + strconv.Itoa(x) + ":" + strconv.Itoa(y)
		},
		OnClipboard: func(text string) { clientClipboard <- text },
	})
	defer stop()

	client, err := Dial(context.Background(), Options{
		Host:               "127.0.0.1",
		Port:               port,
		Shared:             true,
		TrustedFingerprint: fingerprint,
		ConnectTimeout:     5 * time.Second,
		HandshakeTimeout:   5 * time.Second,
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()
	if client.Width() != width || client.Height() != height {
		t.Fatalf("framebuffer size = %dx%d, want %dx%d", client.Width(), client.Height(), width, height)
	}
	if client.DesktopName() != "OpenRMM Test" {
		t.Fatalf("desktop name = %q", client.DesktopName())
	}
	if client.TLSFingerprint() != fingerprint {
		t.Fatalf("TLS fingerprint = %q, want %q", client.TLSFingerprint(), fingerprint)
	}
	if !strings.Contains(client.SecurityDescription(), "X509None") {
		t.Fatalf("security = %q", client.SecurityDescription())
	}

	events := make(chan ServerMessage, 32)
	readErr := make(chan error, 1)
	go func() {
		for {
			message, err := client.ReadServerMessage()
			if err != nil {
				readErr <- err
				return
			}
			events <- message
		}
	}()

	deadline := time.After(5 * time.Second)
	var firstUpdate ServerMessage
	gotCursor := false
	for firstUpdate.LastEncoding == "" || !firstUpdate.Updated || !gotCursor {
		select {
		case message := <-events:
			if message.Type == "cursor" && message.Cursor != nil {
				gotCursor = true
				if message.Cursor.HotspotX != 1 || message.Cursor.Width != 4 {
					t.Fatalf("cursor = %+v", message.Cursor)
				}
			}
			if message.Type == "update" && message.Updated {
				firstUpdate = message
			}
		case <-deadline:
			t.Fatalf("timed out waiting for first update (got update=%+v cursor=%v)", firstUpdate, gotCursor)
		}
	}
	if firstUpdate.LastEncoding != "ZRLE" {
		t.Fatalf("last encoding = %q, want ZRLE", firstUpdate.LastEncoding)
	}
	if got := client.Framebuffer(); !imagesEqual(got, frame) {
		t.Fatal("decoded framebuffer differed from captured frame")
	}
	stats := client.Stats()
	if stats.BytesIn <= 0 || stats.BytesOut <= 0 || stats.Frames == 0 || stats.Width != frame.Bounds().Dx() {
		t.Fatalf("unexpected client stats: %+v", stats)
	}

	if err := client.SendKeyEvent(0x41, true); err != nil {
		t.Fatalf("SendKeyEvent: %v", err)
	}
	if err := client.SendPointerEvent(1, 12, 34); err != nil {
		t.Fatalf("SendPointerEvent: %v", err)
	}
	if err := client.SendClientCutText("hello clipboard"); err != nil {
		t.Fatalf("SendClientCutText: %v", err)
	}
	select {
	case got := <-keyEvents:
		if got != "65:true" {
			t.Fatalf("key event = %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for key event")
	}
	select {
	case got := <-pointerEvents:
		if got != "1:12:34" {
			t.Fatalf("pointer event = %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for pointer event")
	}
	select {
	case got := <-clientClipboard:
		if got != "hello clipboard" {
			t.Fatalf("client clipboard = %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for client clipboard")
	}

	serverClipboard <- "from endpoint"
	waitForMessage(t, events, 3*time.Second, func(message ServerMessage) bool {
		return message.Type == "clipboard" && message.Clipboard == "from endpoint"
	})

	// Change the frame; the pending incremental request should deliver only the
	// changed tile(s).
	frameMu.Lock()
	frame.SetRGBA(70, 40, color.RGBA{R: 1, G: 2, B: 3, A: 255})
	frameMu.Unlock()
	waitForMessage(t, events, 3*time.Second, func(message ServerMessage) bool {
		return message.Type == "update" && message.Updated
	})
	got := client.Framebuffer()
	if got.RGBAAt(70, 40) != (color.RGBA{R: 1, G: 2, B: 3, A: 255}) {
		t.Fatalf("updated pixel = %+v", got.RGBAAt(70, 40))
	}

	_ = client.Close()
	select {
	case <-serveErr:
	case <-time.After(3 * time.Second):
		t.Fatal("server did not stop after client disconnect")
	}
}

func TestDialRejectsPinMismatch(t *testing.T) {
	frame := makeFrame(20, 20, 0)
	_, port, _, serveErr, stop := startTestServer(t, ServerOptions{
		MaxSeconds: 5,
		Capture:    func() (*image.RGBA, error) { return frame, nil },
	})
	defer stop()
	_, err := Dial(context.Background(), Options{
		Host:               "127.0.0.1",
		Port:               port,
		TrustedFingerprint: strings.Repeat("0", 64),
		ConnectTimeout:     3 * time.Second,
		HandshakeTimeout:   3 * time.Second,
	})
	if err == nil || !strings.Contains(err.Error(), "fingerprint mismatch") {
		t.Fatalf("expected fingerprint mismatch, got %v", err)
	}
	select {
	case <-serveErr:
	case <-time.After(3 * time.Second):
		t.Fatal("server handshake did not fail/stop")
	}
}

func TestGenerateEphemeralCertificateIsStableHash(t *testing.T) {
	cert, fingerprint, err := GenerateEphemeralCertificate()
	if err != nil {
		t.Fatal(err)
	}
	if len(fingerprint) != 64 || len(cert.Certificate) != 1 {
		t.Fatalf("bad certificate/fingerprint: %d %d", len(fingerprint), len(cert.Certificate))
	}
	parsed, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	info, err := CertificateInfoFor([]*x509.Certificate{parsed}, "localhost")
	if err != nil {
		t.Fatal(err)
	}
	if info.FingerprintSHA256 != fingerprint {
		t.Fatalf("CertificateInfoFor fingerprint = %q, want %q", info.FingerprintSHA256, fingerprint)
	}
	if info.Subject != "CN=OpenRMM Remote Session" || info.SystemTrusted {
		t.Fatalf("unexpected certificate info: %+v", info)
	}
}

func copyPixels(dst, src *image.RGBA) { copy(dst.Pix, src.Pix) }

func imagesEqual(left, right *image.RGBA) bool {
	if left == nil || right == nil || left.Bounds() != right.Bounds() {
		return false
	}
	return bytesEqual(left.Pix, right.Pix)
}

func bytesEqual(left, right []byte) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func makeCursor() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.SetRGBA(0, 0, color.RGBA{R: 255, A: 255})
	img.SetRGBA(1, 0, color.RGBA{G: 255, A: 255})
	return img
}

func TestProcessFramebufferRequestSendsInitialFullFrameForPendingIncrementalRequest(t *testing.T) {
	width, height := 80, 70
	frame := makeFrame(width, height, 0)
	state := newServerState()
	// Simulate a cursor/UTF-8 pseudo-update causing the client to request an
	// incremental update before the initial full frame was delivered. The
	// incremental request must not suppress the first pixel frame, and once
	// the full frame is sent a later incremental request must only send the
	// changed tile.
	state.request = clientRequest{seq: 1, full: false, x: 0, y: 0, w: width, h: height}
	lastFrame := image.NewRGBA(image.Rect(0, 0, width, height))
	copy(lastFrame.Pix, frame.Pix)
	var encoder *zrle.Encoder
	var writes [][]byte
	write := func(payload []byte) error {
		writes = append(writes, append([]byte(nil), payload...))
		return nil
	}
	opts := ServerOptions{Capture: func() (*image.RGBA, error) { return frame, nil }}

	if err := processFramebufferRequest(state, opts, write, lastFrame, width, height, &encoder); err != nil {
		t.Fatalf("first processFramebufferRequest: %v", err)
	}
	if len(writes) != 1 {
		t.Fatalf("first frame writes = %d, want 1", len(writes))
	}
	rectWidth := int(writes[0][8])<<8 | int(writes[0][9])
	rectHeight := int(writes[0][10])<<8 | int(writes[0][11])
	if rectWidth != width || rectHeight != height {
		t.Fatalf("initial update rect = %dx%d, want %dx%d", rectWidth, rectHeight, width, height)
	}
	if !state.sentFrame {
		t.Fatal("sentFrame should be true after the initial update")
	}

	frame.SetRGBA(70, 40, color.RGBA{R: 1, G: 2, B: 3, A: 255})
	state.request = clientRequest{seq: 2, full: false, x: 0, y: 0, w: width, h: height}
	if err := processFramebufferRequest(state, opts, write, lastFrame, width, height, &encoder); err != nil {
		t.Fatalf("incremental processFramebufferRequest: %v", err)
	}
	if len(writes) != 2 {
		t.Fatalf("incremental writes = %d, want 2", len(writes))
	}
	rectWidth = int(writes[1][8])<<8 | int(writes[1][9])
	rectHeight = int(writes[1][10])<<8 | int(writes[1][11])
	if rectWidth != 16 || rectHeight != 64 {
		t.Fatalf("incremental update rect = %dx%d, want 16x64", rectWidth, rectHeight)
	}
}

func waitForMessage(t *testing.T, events <-chan ServerMessage, timeout time.Duration, match func(ServerMessage) bool) {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case message := <-events:
			if match(message) {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for server message")
		}
	}
}
