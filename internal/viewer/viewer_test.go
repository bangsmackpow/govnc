package viewer

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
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
		{key.NameCommand, 0xFFEB, true},
		{key.NameBack, 0xFF08, true},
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

func TestTranslateKeyEvent(t *testing.T) {
	cases := []struct {
		name string
		goos string
		ev   key.Event
		want uint32
		ok   bool
	}{
		{"windows letter lower", "windows", key.Event{Name: "A"}, 'a', true},
		{"windows letter shift", "windows", key.Event{Name: "A", Modifiers: key.ModShift}, 'A', true},
		{"windows letter ctrl", "windows", key.Event{Name: "A", Modifiers: key.ModCtrl}, 'a', true},
		{"windows letter ctrl shift", "windows", key.Event{Name: "C", Modifiers: key.ModCtrl | key.ModShift}, 'c', true},
		{"windows digit plain", "windows", key.Event{Name: "1"}, '1', true},
		{"windows digit shift", "windows", key.Event{Name: "1", Modifiers: key.ModShift}, '!', true},
		{"windows digit ctrl shift", "windows", key.Event{Name: "1", Modifiers: key.ModCtrl | key.ModShift}, '1', true},
		{"windows oem plus plain quirk", "windows", key.Event{Name: "+"}, '=', true},
		{"windows oem plus shift", "windows", key.Event{Name: "+", Modifiers: key.ModShift}, '+', true},
		{"windows oem plus ctrl", "windows", key.Event{Name: "+", Modifiers: key.ModCtrl}, '=', true},
		{"windows oem semicolon shift", "windows", key.Event{Name: ";", Modifiers: key.ModShift}, ':', true},
		{"windows oem semicolon ctrl", "windows", key.Event{Name: ";", Modifiers: key.ModCtrl}, ';', true},
		{"windows oem slash shift", "windows", key.Event{Name: "/", Modifiers: key.ModShift}, '?', true},
		{"linux shifted symbol", "linux", key.Event{Name: "!"}, '!', true},
		{"linux shifted symbol ctrl shift", "linux", key.Event{Name: "!", Modifiers: key.ModCtrl | key.ModShift}, '1', true},
		{"linux letter ctrl", "linux", key.Event{Name: "C", Modifiers: key.ModCtrl}, 'c', true},
		{"latin1 printable", "windows", key.Event{Name: "é"}, 0xE9, true},
		{"unicode printable", "linux", key.Event{Name: "€"}, 0x010020AC, true},
		{"space", "windows", key.Event{Name: key.NameSpace}, 0x20, true},
		{"tab", "windows", key.Event{Name: key.NameTab, Modifiers: key.ModShift}, 0xFF09, true},
		{"return", "windows", key.Event{Name: key.NameReturn}, 0xFF0D, true},
		{"f11", "windows", key.Event{Name: key.NameF11}, 0xFFC8, true},
		{"control key", "windows", key.Event{Name: key.NameCtrl}, 0xFFE3, true},
		{"unknown", "windows", key.Event{Name: "NoSuchKeyName"}, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := translateKeyEvent(tc.ev, tc.goos)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("translateKeyEvent(%+v, %q) = (0x%X,%v), want (0x%X,%v)", tc.ev, tc.goos, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestMenuIndicesInRange(t *testing.T) {
	v := &viewer{}
	seen := map[int]string{}
	for _, entry := range v.menuEntries(true, true) {
		if entry.separator {
			continue
		}
		if entry.index < 0 || entry.index >= menuIndicesCount {
			t.Fatalf("menu item %q has index %d outside [0,%d)", entry.label, entry.index, menuIndicesCount)
		}
		if previous, ok := seen[entry.index]; ok {
			t.Fatalf("menu items %q and %q share index %d", previous, entry.label, entry.index)
		}
		seen[entry.index] = entry.label
	}
	if len(seen) != menuIndicesCount {
		t.Fatalf("menu has %d indexed items, want %d", len(seen), menuIndicesCount)
	}
	if len(sendKeyShortcuts) != submenuIndicesCount {
		t.Fatalf("sendKeyShortcuts has %d entries, want %d", len(sendKeyShortcuts), submenuIndicesCount)
	}
}

func TestPreferencesRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "govnc", "preferences.json")
	defaults := loadPreferences(path)
	if !defaults.FitMode || defaults.ClipboardMode != "both" || !defaults.AutoHideToolbar {
		t.Fatalf("unexpected defaults: %+v", defaults)
	}
	want := preferences{
		FitMode:         false,
		ViewOnly:        true,
		ClipboardMode:   "receive",
		FullScreen:      true,
		AutoHideToolbar: false,
	}
	if err := savePreferences(path, want); err != nil {
		t.Fatalf("savePreferences: %v", err)
	}
	got := loadPreferences(path)
	if got != want {
		t.Fatalf("loaded preferences = %+v, want %+v", got, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat preferences: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("preferences permissions = %o, want owner-only", info.Mode().Perm())
	}
	if err := os.WriteFile(path, []byte("{bad json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadPreferences(path); got != defaultPreferences() {
		t.Fatalf("corrupt preferences = %+v, want defaults", got)
	}
}

func TestScreenshotFilenameAndPNG(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 11, 12, 345000000, time.Local)
	if got := screenshotFilename("host.example", 5900, "", now); got != "GoVNC_host.example_5900_20261221_101112_345.png" {
		t.Fatalf("screenshotFilename(host) = %q", got)
	}
	wantDesktop := "GoVNC_OpenRMM_Remote__PC_1_20261221_101112_345.png"
	if got := screenshotFilename("", 0, "OpenRMM Remote (PC/1)", now); got != wantDesktop {
		t.Fatalf("screenshotFilename(desktop) = %q, want %q", got, wantDesktop)
	}

	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	img.SetRGBA(1, 1, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	dir := t.TempDir()
	path, err := writeScreenshotPNG(img, dir, screenshotFilename("host", 5900, "", now))
	if err != nil {
		t.Fatalf("writeScreenshotPNG: %v", err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open screenshot: %v", err)
	}
	defer file.Close()
	decoded, err := png.Decode(file)
	if err != nil {
		t.Fatalf("decode screenshot: %v", err)
	}
	if decoded.Bounds().Dx() != 3 || decoded.Bounds().Dy() != 2 {
		t.Fatalf("decoded screenshot dimensions = %v", decoded.Bounds())
	}
	if _, err := writeScreenshotPNG(nil, dir, "empty.png"); err == nil {
		t.Fatal("expected nil image to fail")
	}
}

func TestSendKeySequenceAndShortcuts(t *testing.T) {
	var events []string
	keysyms := []uint32{0xFFE3, 0xFFE9, 0xFFFF}
	err := sendKeySequence(func(keysym uint32, down bool) error {
		events = append(events, fmt.Sprintf("%X:%v", keysym, down))
		return nil
	}, keysyms)
	if err != nil {
		t.Fatalf("sendKeySequence: %v", err)
	}
	want := []string{
		"FFE3:true", "FFE9:true", "FFFF:true",
		"FFFF:false", "FFE9:false", "FFE3:false",
	}
	if strings.Join(events, ",") != strings.Join(want, ",") {
		t.Fatalf("sendKeySequence events = %v, want %v", events, want)
	}
	foundCtrlAltDel := false
	for _, shortcut := range sendKeyShortcuts {
		if shortcut.Label == "Ctrl+Alt+Del" && len(shortcut.Keysyms) == 3 {
			foundCtrlAltDel = true
		}
	}
	if !foundCtrlAltDel {
		t.Fatal("Ctrl+Alt+Del shortcut missing")
	}
}

func TestTelemetryTracker(t *testing.T) {
	var tracker telemetryTracker
	t0 := time.Unix(100, 0)
	if !tracker.update(t0, rfb.Stats{Frames: 5, BytesIn: 1000, BytesOut: 100}) {
		t.Fatal("first telemetry sample should initialize")
	}
	if tracker.update(t0.Add(100*time.Millisecond), rfb.Stats{Frames: 6, BytesIn: 2000, BytesOut: 200}) {
		t.Fatal("samples closer than 250ms should be ignored")
	}
	if !tracker.update(t0.Add(time.Second), rfb.Stats{Frames: 15, BytesIn: 1000 + 20480, BytesOut: 100 + 1024}) {
		t.Fatal("second telemetry sample should update")
	}
	text := tracker.String()
	if !strings.Contains(text, "10.0 fps") || !strings.Contains(text, "20 KB/s in") || !strings.Contains(text, "1 KB/s out") {
		t.Fatalf("telemetry text = %q", text)
	}
	if got := formatByteRate(2 * 1024 * 1024); got != "2.0 MB" {
		t.Fatalf("formatByteRate = %q", got)
	}
}

func TestToolbarChromeVisible(t *testing.T) {
	now := time.Unix(1000, 0)
	if !toolbarChromeVisible(false, true, false, 500, now, time.Time{}) {
		t.Fatal("windowed mode should always show chrome")
	}
	if !toolbarChromeVisible(true, false, false, 500, now, time.Time{}) {
		t.Fatal("auto-hide off should show chrome")
	}
	if toolbarChromeVisible(true, true, false, 500, now, time.Time{}) {
		t.Fatal("full-screen auto-hide should hide chrome after timeout")
	}
	if !toolbarChromeVisible(true, true, true, 10, now, time.Time{}) {
		t.Fatal("pointer at top edge should reveal chrome")
	}
	if !toolbarChromeVisible(true, true, true, 500, now, now.Add(time.Second)) {
		t.Fatal("active reveal window should show chrome")
	}
	if toolbarChromeVisible(true, true, true, 500, now, now.Add(-time.Second)) {
		t.Fatal("expired reveal window should hide chrome")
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
