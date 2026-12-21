//go:build !windows && !linux && !darwin

package platform

import (
	"errors"
	"image"
)

type unsupportedBackend struct{}

func Open() (Backend, error) {
	return nil, errors.New("native capture/input backend is not available on this platform yet")
}

func (unsupportedBackend) Capture() (*image.RGBA, error) {
	return nil, errors.New("capture unsupported")
}
func (unsupportedBackend) Cursor() *CursorImage         { return nil }
func (unsupportedBackend) InjectKey(uint32, bool)       {}
func (unsupportedBackend) InjectPointer(byte, int, int) {}
func (unsupportedBackend) ReadClipboard() (string, error) {
	return "", errors.New("clipboard unsupported")
}
func (unsupportedBackend) WriteClipboard(string) error { return errors.New("clipboard unsupported") }
func (unsupportedBackend) IsSecureDesktop() bool       { return false }
func (unsupportedBackend) Close()                      {}
