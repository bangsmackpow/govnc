//go:build linux

package platform

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

func startXvfb(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("Xvfb")
	if err != nil {
		t.Skip("Xvfb not installed; skipping X11 integration test")
	}
	for disp := 90; disp < 110; disp++ {
		if _, err := os.Stat(fmt.Sprintf("/tmp/.X11-unix/X%d", disp)); err == nil {
			continue
		}
		display := fmt.Sprintf(":%d", disp)
		cmd := exec.Command(bin, display, "-screen", "0", "1024x768x24", "-nolisten", "tcp")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Fatalf("start Xvfb: %v", err)
		}
		stopped := false
		stop := func() {
			if stopped {
				return
			}
			stopped = true
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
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
			time.Sleep(50 * time.Millisecond)
		}
		stop()
		t.Logf("Xvfb on display %s did not become ready: %s", display, strings.TrimSpace(stderr.String()))
	}
	t.Fatal("could not start Xvfb on displays :90-:109")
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
