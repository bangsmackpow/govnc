// Package platform provides the local desktop capture, input injection, and
// clipboard backend used by govnc-server.
package platform

import (
	"image"
)

// Backend is implemented by each operating system's capture/input layer.
type Backend interface {
	Capture() (*image.RGBA, error)
	Cursor() *CursorImage
	InjectKey(keysym uint32, down bool)
	InjectPointer(mask byte, x, y int)
	ReadClipboard() (string, error)
	WriteClipboard(text string) error
	IsSecureDesktop() bool
	Close()
}

// CursorImage is the platform-neutral cursor shape.
type CursorImage struct {
	HotspotX int
	HotspotY int
	Width    int
	Height   int
	Image    *image.RGBA
}
