//go:build linux

package platform

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

type linuxBackend struct {
	mu            sync.Mutex
	conn          *xgb.Conn
	root          xproto.Window
	width         int
	height        int
	pointerMask   byte
	keycodes      map[uint32]keyBinding
	shiftKey      byte
	shiftHeld     bool
	synthShift    bool
	xfixesEnabled bool
}

type keyBinding struct {
	keycode byte
	shift   bool
}

func Open() (Backend, error) {
	if strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland") || (os.Getenv("WAYLAND_DISPLAY") != "" && os.Getenv("GOVNC_ALLOW_XWAYLAND") == "") {
		return nil, errors.New("Wayland sessions are not supported yet by GoVNC; use an X11/Xorg session")
	}
	display := strings.TrimSpace(os.Getenv("DISPLAY"))
	if display == "" {
		return nil, errors.New("no X11 DISPLAY is available for the active graphical session")
	}
	conn, err := xgb.NewConn()
	if err != nil {
		return nil, fmt.Errorf("connect to X11 display %s: %w", display, err)
	}
	setup := xproto.Setup(conn)
	screen := setup.DefaultScreen(conn)
	if screen == nil {
		conn.Close()
		return nil, errors.New("X11 display has no default screen")
	}
	if err := xtest.Init(conn); err != nil {
		conn.Close()
		return nil, fmt.Errorf("X11 XTEST extension unavailable: %w", err)
	}
	b := &linuxBackend{
		conn:     conn,
		root:     screen.Root,
		width:    int(screen.WidthInPixels),
		height:   int(screen.HeightInPixels),
		keycodes: make(map[uint32]keyBinding),
	}
	// XFIXES is optional: without it cursor shapes fall back to frame-embedded
	// pixels rather than failing the session.
	if err := xfixes.Init(conn); err == nil {
		if version, versionErr := xfixes.QueryVersion(conn, 4, 0).Reply(); versionErr == nil && version != nil && version.MajorVersion >= 4 {
			b.xfixesEnabled = true
		}
	}
	b.loadKeymap(int(setup.MinKeycode), int(setup.MaxKeycode))
	return b, nil
}

func (b *linuxBackend) loadKeymap(minKeycode, maxKeycode int) {
	reply, err := xproto.GetKeyboardMapping(b.conn, xproto.Keycode(minKeycode), byte(maxKeycode-minKeycode+1)).Reply()
	if err != nil || reply == nil || reply.KeysymsPerKeycode == 0 {
		return
	}
	cols := int(reply.KeysymsPerKeycode)
	for idx, keysym := range reply.Keysyms {
		if keysym == 0 {
			continue
		}
		keycode := byte(minKeycode + idx/cols)
		col := idx % cols
		ks := uint32(keysym)
		if ks == 0xFFE1 {
			b.shiftKey = keycode
		}
		existing, ok := b.keycodes[ks]
		if !ok || col == 0 || (col == 1 && existing.shift && !existing.isBase()) {
			b.keycodes[ks] = keyBinding{keycode: keycode, shift: col == 1}
		}
	}
	// Prefer unshifted bindings where available.
	for idx, keysym := range reply.Keysyms {
		if keysym == 0 {
			continue
		}
		col := idx % cols
		if col == 0 {
			b.keycodes[uint32(keysym)] = keyBinding{keycode: byte(minKeycode + idx/cols)}
		}
	}
}

func (k keyBinding) isBase() bool { return !k.shift }

func (b *linuxBackend) Capture() (*image.RGBA, error) {
	reply, err := xproto.GetImage(
		b.conn,
		xproto.ImageFormatZPixmap,
		xproto.Drawable(b.root),
		0, 0,
		uint16(b.width), uint16(b.height),
		0xFFFFFFFF,
	).Reply()
	if err != nil {
		return nil, fmt.Errorf("X11 GetImage: %w", err)
	}
	if len(reply.Data) < b.width*b.height*4 {
		return nil, fmt.Errorf("X11 GetImage returned %d bytes for %dx%d", len(reply.Data), b.width, b.height)
	}
	img := image.NewRGBA(image.Rect(0, 0, b.width, b.height))
	// Common X11 true-colour little-endian layout: B,G,R,X bytes per pixel.
	for i := 0; i+3 < len(reply.Data); i += 4 {
		img.Pix[i] = reply.Data[i+2]
		img.Pix[i+1] = reply.Data[i+1]
		img.Pix[i+2] = reply.Data[i]
		img.Pix[i+3] = 255
	}
	return img, nil
}

func (b *linuxBackend) Cursor() *CursorImage {
	if !b.xfixesEnabled {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	reply, err := xfixes.GetCursorImage(b.conn).Reply()
	if err != nil || reply == nil {
		return nil
	}
	return xfixesCursorImage(int(reply.Xhot), int(reply.Yhot), int(reply.Width), int(reply.Height), reply.CursorImage)
}

// xfixesCursorImage converts an XFixes ARGB cursor reply into the platform
// cursor shape. XFixes pixels are premultiplied ARGB; the RFB cursor encoder
// uses a 1-bit mask plus RGB colors.
func xfixesCursorImage(hotspotX, hotspotY int, width, height int, pixels []uint32) *CursorImage {
	if width <= 0 || height <= 0 || width > 256 || height > 256 || len(pixels) < width*height {
		return nil
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for i := 0; i < width*height; i++ {
		argb := pixels[i]
		alpha := uint8(argb >> 24)
		r := uint8(argb >> 16)
		g := uint8(argb >> 8)
		b := uint8(argb)
		if alpha > 0 && alpha < 255 {
			r = uint8(min(255, int(r)*255/int(alpha)))
			g = uint8(min(255, int(g)*255/int(alpha)))
			b = uint8(min(255, int(b)*255/int(alpha)))
		}
		img.Pix[i*4] = r
		img.Pix[i*4+1] = g
		img.Pix[i*4+2] = b
		img.Pix[i*4+3] = alpha
	}
	return &CursorImage{
		HotspotX: hotspotX,
		HotspotY: hotspotY,
		Width:    width,
		Height:   height,
		Image:    img,
	}
}

func (b *linuxBackend) fakeInput(eventType, detail byte, x, y int16) {
	_ = xtest.FakeInputChecked(b.conn, eventType, detail, 0, b.root, x, y, 0).Check()
	b.conn.Sync()
}

func (b *linuxBackend) InjectKey(keysym uint32, down bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	// X11 Unicode keysyms use the 0x01000000 range; fall back to the
	// corresponding Latin-1 keysym if the keymap lacks the Unicode form.
	if keysym&0xFF000000 == 0x01000000 {
		unicode := keysym & 0x00FFFFFF
		if _, ok := b.keycodes[keysym]; !ok {
			if _, ok := b.keycodes[unicode]; ok {
				keysym = unicode
			} else if unicode >= 0x20 && unicode <= 0x7E {
				keysym = unicode
			}
		}
	}
	// Explicit Shift_L/Shift_R tracking avoids emitting duplicate shift
	// presses when the remote viewer already holds Shift.
	if keysym == 0xFFE1 || keysym == 0xFFE2 {
		b.shiftHeld = down
	}
	binding, ok := b.keycodes[keysym]
	if !ok {
		// Try printable Latin-1 keysymmetric aliases.
		if keysym >= 0x20 && keysym <= 0x7E {
			binding, ok = b.keycodes[keysym]
		}
		if !ok {
			return
		}
	}
	if down {
		if binding.shift && b.shiftKey != 0 && !b.shiftHeld && !b.synthShift {
			b.fakeInput(xproto.KeyPress, b.shiftKey, 0, 0)
			b.synthShift = true
		}
		b.fakeInput(xproto.KeyPress, binding.keycode, 0, 0)
		return
	}
	b.fakeInput(xproto.KeyRelease, binding.keycode, 0, 0)
	if binding.shift && b.shiftKey != 0 && b.synthShift && !b.shiftHeld {
		b.fakeInput(xproto.KeyRelease, b.shiftKey, 0, 0)
		b.synthShift = false
	}
}

func (b *linuxBackend) InjectPointer(mask byte, x, y int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	if x >= b.width {
		x = b.width - 1
	}
	if y >= b.height {
		y = b.height - 1
	}
	b.fakeInput(xproto.MotionNotify, 0, int16(x), int16(y))
	prev := b.pointerMask
	changed := prev ^ mask
	sendButton := func(bit byte, button byte) {
		if changed&bit == 0 {
			return
		}
		if mask&bit != 0 {
			b.fakeInput(xproto.ButtonPress, button, int16(x), int16(y))
		} else {
			b.fakeInput(xproto.ButtonRelease, button, int16(x), int16(y))
		}
	}
	sendButton(1, 1)
	sendButton(2, 2)
	sendButton(4, 3)
	if mask&8 != 0 && prev&8 == 0 {
		b.fakeInput(xproto.ButtonPress, 4, int16(x), int16(y))
		b.fakeInput(xproto.ButtonRelease, 4, int16(x), int16(y))
	}
	if mask&16 != 0 && prev&16 == 0 {
		b.fakeInput(xproto.ButtonPress, 5, int16(x), int16(y))
		b.fakeInput(xproto.ButtonRelease, 5, int16(x), int16(y))
	}
	b.pointerMask = mask &^ 24
}

const clipboardCommandTimeout = 3 * time.Second

func runClipboardOutput(path string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), clipboardCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = os.Environ()
	return cmd.Output()
}

func runClipboardInput(path, text string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), clipboardCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Stdin = strings.NewReader(text)
	cmd.Env = os.Environ()
	return cmd.Run()
}

func (b *linuxBackend) ReadClipboard() (string, error) {
	if path, err := exec.LookPath("xclip"); err == nil {
		out, err := runClipboardOutput(path, "-selection", "clipboard", "-o")
		if err != nil {
			return "", nil
		}
		return string(out), nil
	}
	if path, err := exec.LookPath("xsel"); err == nil {
		out, err := runClipboardOutput(path, "--clipboard", "--output")
		if err != nil {
			return "", nil
		}
		return string(out), nil
	}
	return "", errors.New("xclip or xsel is required for X11 clipboard sync")
}

func (b *linuxBackend) WriteClipboard(text string) error {
	if path, err := exec.LookPath("xclip"); err == nil {
		return runClipboardInput(path, text, "-selection", "clipboard", "-i")
	}
	if path, err := exec.LookPath("xsel"); err == nil {
		return runClipboardInput(path, text, "--clipboard", "--input")
	}
	return errors.New("xclip or xsel is required for X11 clipboard sync")
}

func (b *linuxBackend) IsSecureDesktop() bool { return false }

func (b *linuxBackend) Close() {
	if b.conn != nil {
		b.conn.Close()
	}
}

var _ = binary.LittleEndian
