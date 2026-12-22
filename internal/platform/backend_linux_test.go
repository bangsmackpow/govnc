//go:build linux

package platform

import (
	"bufio"
	"bytes"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"
)

func startXvfb(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("Xvfb")
	if err != nil {
		t.Skip("Xvfb not installed; skipping X11 integration test")
	}
	// In WSL with WSLg active, /tmp/.X11-unix is a read-only bind mount, so Xvfb
	// cannot create a Unix socket there. Use an explicit localhost TCP display
	// in that environment; CI and normal Linux hosts use the Unix socket path.
	if probe, probeErr := os.CreateTemp("/tmp/.X11-unix", ".openrmm-x11-probe-"); probeErr != nil {
		return startXvfbTCP(t, bin)
	} else {
		_ = probe.Close()
		_ = os.Remove(probe.Name())
	}

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("create Xvfb display pipe: %v", err)
	}
	// -displayfd asks Xvfb to pick a free display and write its number once it
	// is listening, which avoids races with stale locks/sockets.
	cmd := exec.Command(bin, "-displayfd", "3", "-screen", "0", "1024x768x24", "-nolisten", "tcp", "-noreset")
	cmd.ExtraFiles = []*os.File{writer}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		_ = reader.Close()
		_ = writer.Close()
		t.Fatalf("start Xvfb: %v", err)
	}
	_ = writer.Close()
	stopped := false
	var waitDone chan struct{}
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		if cmd.Process != nil {
			_ = cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-waitDone:
			case <-time.After(2 * time.Second):
				_ = cmd.Process.Kill()
				<-waitDone
			}
		}
		_ = reader.Close()
	}
	waitDone = make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(waitDone)
	}()
	t.Cleanup(stop)

	displayCh := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(reader)
		if scanner.Scan() {
			displayCh <- strings.TrimSpace(scanner.Text())
		}
	}()
	var display string
	select {
	case number := <-displayCh:
		if number == "" {
			stop()
			t.Fatalf("Xvfb returned an empty display number: %s", strings.TrimSpace(stderr.String()))
		}
		display = ":" + number
	case <-waitDone:
		t.Fatalf("Xvfb exited before reporting a display number: %s", strings.TrimSpace(stderr.String()))
	case <-time.After(10 * time.Second):
		stop()
		t.Fatalf("Xvfb did not report a display number: %s", strings.TrimSpace(stderr.String()))
	}
	t.Setenv("DISPLAY", display)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := xgb.NewConn()
		if err == nil {
			conn.Close()
			return display
		}
		time.Sleep(25 * time.Millisecond)
	}
	stop()
	t.Fatalf("Xvfb on display %s did not become connectable: %s", display, strings.TrimSpace(stderr.String()))
	return ""
}

func startXvfbTCP(t *testing.T, bin string) string {
	t.Helper()
	number := 100 + os.Getpid()%500
	for attempts := 0; attempts < 100; attempts++ {
		if _, err := os.Stat(fmt.Sprintf("/tmp/.X%d-lock", number)); os.IsNotExist(err) {
			conn, dialErr := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", 6000+number), 50*time.Millisecond)
			if dialErr != nil {
				break
			}
			_ = conn.Close()
		}
		number++
	}
	display := fmt.Sprintf("127.0.0.1:%d", number)
	cmd := exec.Command(bin, fmt.Sprintf(":%d", number), "-screen", "0", "1024x768x24", "-nolisten", "local", "-listen", "tcp", "-ac", "-noreset")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start Xvfb on %s: %v", display, err)
	}
	waitDone := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(waitDone)
	}()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-waitDone:
		case <-time.After(2 * time.Second):
			_ = cmd.Process.Kill()
			<-waitDone
		}
	}
	t.Cleanup(stop)
	t.Setenv("DISPLAY", display)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := xgb.NewConn()
		if err == nil {
			conn.Close()
			return display
		}
		select {
		case <-waitDone:
			t.Fatalf("Xvfb exited before serving %s: %s", display, strings.TrimSpace(stderr.String()))
		default:
		}
		time.Sleep(25 * time.Millisecond)
	}
	stop()
	t.Fatalf("Xvfb on display %s did not become connectable: %s", display, strings.TrimSpace(stderr.String()))
	return ""
}

func TestOpenRejectsWaylandAndMissingDisplay(t *testing.T) {
	t.Setenv("XDG_SESSION_TYPE", "wayland")
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	t.Setenv("GOVNC_ALLOW_XWAYLAND", "")
	t.Setenv("DISPLAY", ":99")
	if _, err := Open(); err == nil || !strings.Contains(err.Error(), "Wayland") {
		t.Fatalf("expected Wayland refusal, got %v", err)
	}
	t.Setenv("XDG_SESSION_TYPE", "x11")
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("DISPLAY", "")
	if _, err := Open(); err == nil || !strings.Contains(err.Error(), "DISPLAY") {
		t.Fatalf("expected missing DISPLAY error, got %v", err)
	}
}

func TestXFixesCursorConversion(t *testing.T) {
	// Opaque red pixel, 50% alpha green pixel (premultiplied A=0x80,G=0x40),
	// and a transparent pixel.
	pixels := []uint32{
		0xFFFF0000,
		0x80004000,
		0x00000000,
		0xFF0000FF,
	}
	cursor := xfixesCursorImage(2, 3, 2, 2, pixels)
	if cursor == nil || cursor.Width != 2 || cursor.Height != 2 || cursor.HotspotX != 2 || cursor.HotspotY != 3 {
		t.Fatalf("unexpected cursor: %+v", cursor)
	}
	if got := cursor.Image.RGBAAt(0, 0); got.R != 255 || got.G != 0 || got.A != 255 {
		t.Fatalf("opaque red pixel = %+v", got)
	}
	if got := cursor.Image.RGBAAt(1, 0); got.G != 127 || got.A != 128 {
		t.Fatalf("semi-transparent green pixel = %+v", got)
	}
	if got := cursor.Image.RGBAAt(0, 1); got.A != 0 {
		t.Fatalf("transparent pixel should have zero alpha, got %+v", got)
	}
	if cursor := xfixesCursorImage(0, 0, 0, 1, pixels); cursor != nil {
		t.Fatal("zero-width cursor should be rejected")
	}
}

func TestX11BackendCaptureAndInput(t *testing.T) {
	display := startXvfb(t)
	t.Setenv("DISPLAY", display)
	t.Setenv("XDG_SESSION_TYPE", "x11")
	t.Setenv("WAYLAND_DISPLAY", "")
	backend, err := Open()
	if err != nil {
		t.Fatalf("Open X11 backend on %s: %v", display, err)
	}
	defer backend.Close()
	b, ok := backend.(*linuxBackend)
	if !ok {
		t.Fatalf("unexpected backend type %T", backend)
	}

	cursor := backend.Cursor()
	if b.xfixesEnabled && cursor == nil {
		reply, replyErr := xfixes.GetCursorImage(b.conn).Reply()
		t.Fatalf("XFixes is available but Cursor returned nil; reply=%+v err=%v", reply, replyErr)
	}
	if cursor != nil {
		if cursor.Width <= 0 || cursor.Height <= 0 || cursor.Image == nil ||
			cursor.Image.Bounds().Dx() != cursor.Width || cursor.Image.Bounds().Dy() != cursor.Height {
			t.Fatalf("invalid X11 cursor shape: %+v", cursor)
		}
	}

	frame, err := backend.Capture()
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if frame == nil || frame.Bounds().Dx() != 1024 || frame.Bounds().Dy() != 768 {
		t.Fatalf("unexpected capture frame: %v", frame.Bounds())
	}
	if len(frame.Pix) != 1024*768*4 {
		t.Fatalf("unexpected capture pixel length %d", len(frame.Pix))
	}

	backend.InjectPointer(0, 123, 234)
	reply, err := xproto.QueryPointer(b.conn, b.root).Reply()
	if err != nil {
		t.Fatalf("QueryPointer: %v", err)
	}
	if int(reply.RootX) != 123 || int(reply.RootY) != 234 {
		t.Fatalf("pointer moved to (%d,%d), want (123,234)", reply.RootX, reply.RootY)
	}
	backend.InjectPointer(1, 123, 234)
	reply, err = xproto.QueryPointer(b.conn, b.root).Reply()
	if err != nil {
		t.Fatalf("QueryPointer after press: %v", err)
	}
	if reply.Mask&xproto.KeyButMaskButton1 == 0 {
		t.Fatalf("button 1 not pressed, mask=0x%X", reply.Mask)
	}
	backend.InjectPointer(0, 123, 234)
	reply, err = xproto.QueryPointer(b.conn, b.root).Reply()
	if err != nil {
		t.Fatalf("QueryPointer after release: %v", err)
	}
	if reply.Mask&xproto.KeyButMaskButton1 != 0 {
		t.Fatalf("button 1 still pressed, mask=0x%X", reply.Mask)
	}

	binding, ok := b.keycodes['a']
	if !ok {
		b.loadKeymap(8, 255)
		binding, ok = b.keycodes['a']
	}
	if !ok {
		t.Fatal("keymap has no binding for 'a'")
	}
	keyPressed := func(keycode byte) bool {
		km, err := xproto.QueryKeymap(b.conn).Reply()
		if err != nil {
			t.Fatalf("QueryKeymap: %v", err)
		}
		return km.Keys[keycode/8]&(1<<(keycode%8)) != 0
	}
	backend.InjectKey('a', true)
	if !keyPressed(binding.keycode) {
		t.Fatal("'a' key was not pressed")
	}
	backend.InjectKey('a', false)
	if keyPressed(binding.keycode) {
		t.Fatal("'a' key remained pressed after release")
	}

	if upper, ok := b.keycodes['A']; ok && upper.shift && b.shiftKey != 0 {
		backend.InjectKey('A', true)
		if !keyPressed(upper.keycode) {
			t.Fatal("'A' key was not pressed")
		}
		if !keyPressed(b.shiftKey) {
			t.Fatal("synthetic Shift was not pressed for 'A'")
		}
		backend.InjectKey('A', false)
		if keyPressed(upper.keycode) || keyPressed(b.shiftKey) {
			t.Fatal("'A' key or synthetic Shift remained pressed after release")
		}
	}

	if _, err := exec.LookPath("xclip"); err == nil {
		if err := backend.WriteClipboard("govnc x11 clipboard"); err != nil {
			t.Fatalf("WriteClipboard: %v", err)
		}
		var got string
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			got, _ = backend.ReadClipboard()
			if got == "govnc x11 clipboard" {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if got != "govnc x11 clipboard" {
			t.Fatalf("ReadClipboard = %q", got)
		}
	}
}
