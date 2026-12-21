package viewer

import (
	"errors"
	"image"
	"io"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"

	"github.com/bangsmackpow/govnc/internal/rfb"
)

func TestMapPointerToFrame(t *testing.T) {
	rect := image.Rect(100, 50, 900, 550) // 800x500 drawn from a 1600x1000 frame
	cases := []struct {
		name      string
		pos       f32.Point
		rect      image.Rectangle
		scale     float32
		wantX     int
		wantY     int
		wantValid bool
	}{
		{"top left", f32.Pt(100, 50), rect, 0.5, 0, 0, true},
		{"center", f32.Pt(500, 300), rect, 0.5, 800, 500, true},
		{"bottom right inside", f32.Pt(899, 549), rect, 0.5, 1598, 998, true},
		{"just outside bottom right", f32.Pt(900, 550), rect, 0.5, 0, 0, false},
		{"left outside", f32.Pt(99, 50), rect, 0.5, 0, 0, false},
		{"one to one", f32.Pt(110, 160), image.Rect(100, 50, 900, 550), 1, 10, 110, true},
		{"empty rect", f32.Pt(0, 0), image.Rectangle{}, 1, 0, 0, false},
		{"zero scale", f32.Pt(0, 0), rect, 0, 0, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			x, y, ok := mapPointerToFrame(tc.pos, tc.rect, tc.scale)
			if ok != tc.wantValid || x != tc.wantX || y != tc.wantY {
				t.Fatalf("mapPointerToFrame = (%d,%d,%v), want (%d,%d,%v)", x, y, ok, tc.wantX, tc.wantY, tc.wantValid)
			}
		})
	}
}

func TestReconnectDelay(t *testing.T) {
	want := []time.Duration{
		time.Second, time.Second, 2 * time.Second, 4 * time.Second,
		8 * time.Second, 15 * time.Second, 30 * time.Second, 30 * time.Second,
	}
	for attempt, expected := range want {
		if got := reconnectDelay(attempt); got != expected {
			t.Fatalf("reconnectDelay(%d) = %v, want %v", attempt, got, expected)
		}
	}
}

func TestIsRetryableConnectError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"auth", &rfb.AuthError{Message: "Authentication failed"}, false},
		{"protocol", &rfb.ProtocolError{Message: "bad version"}, false},
		{"transient connect", &rfb.ConnectError{Message: "connect failed", Transient: true, Err: io.EOF}, true},
		{"permanent connect", &rfb.ConnectError{Message: "host is required", Transient: false}, false},
		{"certificate rejection", &rfb.ConnectError{Message: "TLS certificate is not trusted", Transient: true}, false},
		{"x509 error", &rfb.ConnectError{Message: "TLS handshake failed: x509: certificate signed by unknown authority", Transient: true}, false},
		{"fingerprint mismatch", &rfb.ConnectError{Message: "TLS handshake failed: TLS certificate fingerprint mismatch", Transient: true}, false},
		{"other error", errors.New("boom"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isRetryableConnectError(tc.err); got != tc.want {
				t.Fatalf("isRetryableConnectError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestIsRetryableDisconnect(t *testing.T) {
	if !isRetryableDisconnect(nil) {
		t.Fatal("clean disconnect should be retryable")
	}
	if !isRetryableDisconnect(io.EOF) {
		t.Fatal("EOF should be retryable")
	}
	if !isRetryableDisconnect(errors.New("connection reset by peer")) {
		t.Fatal("read error should be retryable")
	}
	if isRetryableDisconnect(&rfb.AuthError{Message: "auth"}) {
		t.Fatal("auth error should not be retryable")
	}
	if isRetryableDisconnect(&rfb.ProtocolError{Message: "bad message"}) {
		t.Fatal("protocol error should not be retryable")
	}
}

func TestNormalizeClipboard(t *testing.T) {
	got := normalizeClipboard("a\r\nb\rc\n")
	if got != "a\nb\nc\n" {
		t.Fatalf("normalizeClipboard = %q", got)
	}
	if maxViewerClipboard != 1024*1024 {
		t.Fatalf("unexpected clipboard cap %d", maxViewerClipboard)
	}
}

func TestClipboardModeCycle(t *testing.T) {
	mode := "both"
	want := []string{"send", "receive", "off", "both"}
	for _, expected := range want {
		mode = cycleClipboardMode(mode)
		if mode != expected {
			t.Fatalf("cycleClipboardMode -> %q, want %q", mode, expected)
		}
	}
	if !clipboardAllowsSend("both") || !clipboardAllowsSend("send") || !clipboardAllowsSend("") {
		t.Fatal("expected send allowed for both/send/empty")
	}
	if clipboardAllowsSend("receive") || clipboardAllowsSend("off") {
		t.Fatal("expected send disallowed for receive/off")
	}
	if !clipboardAllowsReceive("both") || !clipboardAllowsReceive("receive") || !clipboardAllowsReceive("") {
		t.Fatal("expected receive allowed for both/receive/empty")
	}
	if clipboardAllowsReceive("send") || clipboardAllowsReceive("off") {
		t.Fatal("expected receive disallowed for send/off")
	}
}

func TestFormatFingerprintLines(t *testing.T) {
	fp := strings.Repeat("00112233445566778899aabbccddeeff", 4)
	got := formatFingerprintLines(fp)
	lines := strings.Split(got, "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 fingerprint lines, got %d: %q", len(lines), got)
	}
	if lines[0] != "00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF" {
		t.Fatalf("unexpected first line %q", lines[0])
	}
}

func TestKeyNameToKeysym(t *testing.T) {
	cases := []struct {
		name key.Name
		want uint32
		ok   bool
	}{
		{key.NameReturn, 0xFF0D, true},
		{key.NameDeleteForward, 0xFFFF, true},
		{key.NameF11, 0xFFC8, true},
		{key.NameCtrl, 0xFFE3, true},
		{key.Name("a"), 'a', true},
		{key.Name("NoSuchKeyName"), 0, false},
	}
	for _, tc := range cases {
		got, ok := keyNameToKeysym(tc.name)
		if got != tc.want || ok != tc.ok {
			t.Fatalf("keyNameToKeysym(%q) = (0x%X,%v), want (0x%X,%v)", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestAskPromptRoundTrip(t *testing.T) {
	v := &viewer{
		promptCh: make(chan promptRequest, 4),
		done:     make(chan struct{}),
	}
	abort := make(chan struct{})
	type result struct {
		resp promptResponse
		err  error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := v.askPrompt(promptPassword, rfb.CertificateInfo{}, abort)
		done <- result{resp, err}
	}()
	req := <-v.promptCh
	if req.kind != promptPassword {
		t.Fatalf("unexpected prompt kind %v", req.kind)
	}
	req.response <- promptResponse{password: "secret"}
	got := <-done
	if got.err != nil || got.resp.password != "secret" {
		t.Fatalf("unexpected prompt result %+v", got)
	}
}

func TestAskPromptAbort(t *testing.T) {
	v := &viewer{
		promptCh: make(chan promptRequest, 4),
		done:     make(chan struct{}),
	}
	abort := make(chan struct{})
	close(abort)
	done := make(chan error, 1)
	go func() {
		_, err := v.askPrompt(promptCertificate, rfb.CertificateInfo{}, abort)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, errPromptCanceled) {
			t.Fatalf("expected errPromptCanceled, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("askPrompt did not return after abort")
	}
}
