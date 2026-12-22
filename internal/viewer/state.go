package viewer

import (
	"errors"
	"image"
	"strings"
	"time"

	"gioui.org/f32"

	"github.com/bangsmackpow/govnc/internal/rfb"
)

// mapPointerToFrame converts a canvas-local pointer position into framebuffer
// coordinates using the current image rect and scale.
func mapPointerToFrame(pos f32.Point, rect image.Rectangle, scale float32) (int, int, bool) {
	if rect.Empty() || scale <= 0 {
		return 0, 0, false
	}
	relX := int(pos.X) - rect.Min.X
	relY := int(pos.Y) - rect.Min.Y
	if relX < 0 || relY < 0 || relX >= rect.Dx() || relY >= rect.Dy() {
		return 0, 0, false
	}
	return int(float32(relX) / scale), int(float32(relY) / scale), true
}

// reconnectDelay implements the 1/2/4/8/15/30 second backoff schedule.
func reconnectDelay(attempt int) time.Duration {
	switch {
	case attempt <= 1:
		return time.Second
	case attempt == 2:
		return 2 * time.Second
	case attempt == 3:
		return 4 * time.Second
	case attempt == 4:
		return 8 * time.Second
	case attempt == 5:
		return 15 * time.Second
	default:
		return 30 * time.Second
	}
}

// toolbarChromeVisible decides whether the controls/status chrome is shown.
// In full-screen auto-hide mode it appears while the pointer is near the top
// edge or during the short reveal window, and otherwise gives the desktop the
// entire window.
func toolbarChromeVisible(fullScreen, autoHide, pointerInside bool, pointerY float32, now, shownUntil time.Time) bool {
	if !fullScreen || !autoHide {
		return true
	}
	if pointerInside && pointerY <= 24 {
		return true
	}
	return now.Before(shownUntil)
}

func isRetryableConnectError(err error) bool {
	if err == nil {
		return false
	}
	var authErr *rfb.AuthError
	if errors.As(err, &authErr) {
		return false
	}
	var protoErr *rfb.ProtocolError
	if errors.As(err, &protoErr) {
		return false
	}
	var connectErr *rfb.ConnectError
	if errors.As(err, &connectErr) {
		if !connectErr.Transient {
			return false
		}
		message := strings.ToLower(err.Error())
		if strings.Contains(message, "certificate") || strings.Contains(message, "x509") || strings.Contains(message, "not trusted") || strings.Contains(message, "fingerprint mismatch") {
			return false
		}
		return true
	}
	return false
}

func isRetryableDisconnect(err error) bool {
	if err == nil {
		return true
	}
	var authErr *rfb.AuthError
	if errors.As(err, &authErr) {
		return false
	}
	var protoErr *rfb.ProtocolError
	if errors.As(err, &protoErr) {
		return false
	}
	return true
}
