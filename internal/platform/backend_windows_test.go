//go:build windows

package platform

import (
	"os"
	"testing"
)

func TestWindowsBackendDesktopSmoke(t *testing.T) {
	if os.Getenv("GOVNC_WINDOWS_DESKTOP_TEST") == "" {
		t.Skip("set GOVNC_WINDOWS_DESKTOP_TEST=1 to exercise live Windows capture/cursor/clipboard")
	}
	backend, err := Open()
	if err != nil {
		t.Fatalf("Open Windows backend: %v", err)
	}
	defer backend.Close()

	frame, err := backend.Capture()
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if frame == nil || frame.Bounds().Dx() <= 0 || frame.Bounds().Dy() <= 0 {
		t.Fatalf("unexpected capture frame bounds: %v", frame.Bounds())
	}
	t.Logf("captured %dx%d", frame.Bounds().Dx(), frame.Bounds().Dy())

	cursor := backend.Cursor()
	if cursor != nil && cursor.Image != nil {
		if cursor.Width <= 0 || cursor.Height <= 0 || cursor.Image.Bounds().Dx() != cursor.Width {
			t.Fatalf("invalid cursor shape %dx%d image=%v", cursor.Width, cursor.Height, cursor.Image.Bounds())
		}
		t.Logf("cursor %dx%d hotspot=(%d,%d)", cursor.Width, cursor.Height, cursor.HotspotX, cursor.HotspotY)
	}

	original, _ := backend.ReadClipboard()
	if err := backend.WriteClipboard("govnc windows clipboard test"); err != nil {
		t.Fatalf("WriteClipboard: %v", err)
	}
	got, err := backend.ReadClipboard()
	if err != nil {
		t.Fatalf("ReadClipboard: %v", err)
	}
	if got != "govnc windows clipboard test" {
		t.Fatalf("ReadClipboard = %q", got)
	}
	if original != "" {
		_ = backend.WriteClipboard(original)
	}
}
