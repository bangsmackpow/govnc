//go:build windows

package platform

import (
	"errors"
	"fmt"
	"image"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	smCxScreen = 0
	smCyScreen = 1

	dibRgbColors = 0
	srcCopy      = 0x00CC0020
	captureBlt   = 0x40000000

	inputMouse    = 0
	inputKeyboard = 1

	keyEventfKeyUp   = 0x0002
	keyEventfUnicode = 0x0004

	mouseEventfMove       = 0x0001
	mouseEventfLeftDown   = 0x0002
	mouseEventfLeftUp     = 0x0004
	mouseEventfRightDown  = 0x0008
	mouseEventfRightUp    = 0x0010
	mouseEventfMiddleDown = 0x0020
	mouseEventfMiddleUp   = 0x0040
	mouseEventfWheel      = 0x0800
	mouseEventfAbsolute   = 0x8000

	cfUnicodeText = 13
	gmemMoveable  = 0x0002
)

var (
	user32                  = windows.NewLazySystemDLL("user32.dll")
	gdi32                   = windows.NewLazySystemDLL("gdi32.dll")
	kernel32                = windows.NewLazySystemDLL("kernel32.dll")
	procGetDC               = user32.NewProc("GetDC")
	procReleaseDC           = user32.NewProc("ReleaseDC")
	procGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	procSendInput           = user32.NewProc("SendInput")
	procOpenClipboard       = user32.NewProc("OpenClipboard")
	procCloseClipboard      = user32.NewProc("CloseClipboard")
	procEmptyClipboard      = user32.NewProc("EmptyClipboard")
	procGetClipboardData    = user32.NewProc("GetClipboardData")
	procSetClipboardData    = user32.NewProc("SetClipboardData")
	procCreateCompatibleDC  = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBmp = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject        = gdi32.NewProc("SelectObject")
	procBitBlt              = gdi32.NewProc("BitBlt")
	procDeleteObject        = gdi32.NewProc("DeleteObject")
	procDeleteDC            = gdi32.NewProc("DeleteDC")
	procGetDIBits           = gdi32.NewProc("GetDIBits")
	procGlobalAlloc         = kernel32.NewProc("GlobalAlloc")
	procGlobalLock          = kernel32.NewProc("GlobalLock")
	procGlobalUnlock        = kernel32.NewProc("GlobalUnlock")
)

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type mouseInput struct {
	Dx          int32
	Dy          int32
	MouseData   uint32
	DwFlags     uint32
	Time        uint32
	DwExtraInfo uintptr
}

type keyboardInput struct {
	WVk         uint16
	WScan       uint16
	DwFlags     uint32
	Time        uint32
	DwExtraInfo uintptr
}

type input struct {
	Type uint32
	_    uint32
	Mi   mouseInput
}

type windowsBackend struct {
	width       int
	height      int
	pointerMask byte
}

func Open() (Backend, error) {
	width, _, _ := procGetSystemMetrics.Call(smCxScreen)
	height, _, _ := procGetSystemMetrics.Call(smCyScreen)
	if width == 0 || height == 0 {
		return nil, errors.New("no interactive Windows desktop is available")
	}
	return &windowsBackend{width: int(width), height: int(height)}, nil
}

func (b *windowsBackend) Capture() (*image.RGBA, error) {
	width, height := b.width, b.height
	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return nil, errors.New("GetDC failed")
	}
	defer procReleaseDC.Call(0, screenDC)
	memDC, _, _ := procCreateCompatibleDC.Call(screenDC)
	if memDC == 0 {
		return nil, errors.New("CreateCompatibleDC failed")
	}
	defer procDeleteDC.Call(memDC)
	bitmap, _, _ := procCreateCompatibleBmp.Call(screenDC, uintptr(width), uintptr(height))
	if bitmap == 0 {
		return nil, errors.New("CreateCompatibleBitmap failed")
	}
	defer procDeleteObject.Call(bitmap)
	old, _, _ := procSelectObject.Call(memDC, bitmap)
	if old != 0 {
		defer procSelectObject.Call(memDC, old)
	}
	result, _, callErr := procBitBlt.Call(memDC, 0, 0, uintptr(width), uintptr(height), screenDC, 0, 0, srcCopy|captureBlt)
	if result == 0 {
		return nil, fmt.Errorf("BitBlt failed: %v", callErr)
	}
	bmi := bitmapInfoHeader{
		Size:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		Width:       int32(width),
		Height:      -int32(height), // top-down
		Planes:      1,
		BitCount:    32,
		Compression: 0,
		SizeImage:   uint32(width * height * 4),
	}
	buffer := make([]byte, width*height*4)
	lines, _, callErr := procGetDIBits.Call(
		memDC, bitmap, 0, uintptr(height),
		uintptr(unsafe.Pointer(&buffer[0])),
		uintptr(unsafe.Pointer(&bmi)),
		dibRgbColors,
	)
	if lines == 0 {
		return nil, fmt.Errorf("GetDIBits failed: %v", callErr)
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for i := 0; i+3 < len(buffer); i += 4 {
		img.Pix[i] = buffer[i+2]
		img.Pix[i+1] = buffer[i+1]
		img.Pix[i+2] = buffer[i]
		img.Pix[i+3] = 255
	}
	return img, nil
}

func (b *windowsBackend) Cursor() *CursorImage { return nil }

func (b *windowsBackend) sendInput(in input) error {
	size := unsafe.Sizeof(in)
	result, _, callErr := procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), size)
	if result == 0 {
		return fmt.Errorf("SendInput failed: %v", callErr)
	}
	return nil
}

func virtualKeyForKeysym(keysym uint32) (uint16, bool) {
	switch keysym {
	case 0xFF08:
		return 0x08, true
	case 0xFF09:
		return 0x09, true
	case 0xFF0D:
		return 0x0D, true
	case 0xFF13:
		return 0x13, true
	case 0xFF14:
		return 0x14, true
	case 0xFF1B:
		return 0x1B, true
	case 0xFF50:
		return 0x24, true
	case 0xFF51:
		return 0x25, true
	case 0xFF52:
		return 0x26, true
	case 0xFF53:
		return 0x27, true
	case 0xFF54:
		return 0x28, true
	case 0xFF55:
		return 0x21, true
	case 0xFF56:
		return 0x22, true
	case 0xFF57:
		return 0x23, true
	case 0xFF61:
		return 0x2C, true
	case 0xFF63:
		return 0x2D, true
	case 0xFF67:
		return 0x5D, true
	case 0xFF7F:
		return 0x90, true
	case 0xFF8D:
		return 0x0D, true
	case 0xFFFF:
		return 0x2E, true
	case 0xFFE1, 0xFFE2:
		return 0xA0, true
	case 0xFFE3, 0xFFE4:
		return 0xA2, true
	case 0xFFE7, 0xFFE8:
		return 0x5B, true
	case 0xFFE9, 0xFFEA:
		return 0xA4, true
	case 0xFFEB, 0xFFEC:
		return 0x5B, true
	}
	if keysym >= 0xFFBE && keysym <= 0xFFC9 {
		return uint16(0x70 + (keysym - 0xFFBE)), true
	}
	return 0, false
}

func (b *windowsBackend) InjectKey(keysym uint32, down bool) {
	var in input
	in.Type = inputKeyboard
	key := (*keyboardInput)(unsafe.Pointer(&in.Mi))
	if vk, ok := virtualKeyForKeysym(keysym); ok {
		key.WVk = vk
		key.WScan = uint16(vk)
	} else {
		r := keysym
		if r > 0xFFFF {
			return
		}
		key.WScan = uint16(r)
		key.DwFlags = keyEventfUnicode
	}
	if !down {
		key.DwFlags |= keyEventfKeyUp
	}
	_ = b.sendInput(in)
}

func (b *windowsBackend) InjectPointer(mask byte, x, y int) {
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
	normX := uint32(int64(x) * 65535 / int64(max(1, b.width-1)))
	normY := uint32(int64(y) * 65535 / int64(max(1, b.height-1)))
	var move input
	move.Type = inputMouse
	move.Mi.Dx = int32(normX)
	move.Mi.Dy = int32(normY)
	move.Mi.DwFlags = mouseEventfMove | mouseEventfAbsolute
	b.sendMouse(move)

	prev := b.pointerMask
	changed := prev ^ mask
	sendButton := func(bit byte, downFlag, upFlag uint32) {
		if changed&bit == 0 {
			return
		}
		var in input
		in.Type = inputMouse
		if mask&bit != 0 {
			in.Mi.DwFlags = downFlag
		} else {
			in.Mi.DwFlags = upFlag
		}
		b.sendMouse(in)
	}
	sendButton(1, mouseEventfLeftDown, mouseEventfLeftUp)
	sendButton(2, mouseEventfMiddleDown, mouseEventfMiddleUp)
	sendButton(4, mouseEventfRightDown, mouseEventfRightUp)
	// Wheel bits are transient; RFB sets bit 8 for up and bit 16 for down.
	if mask&8 != 0 && prev&8 == 0 {
		var in input
		in.Type = inputMouse
		in.Mi.MouseData = uint32(int32(120))
		in.Mi.DwFlags = mouseEventfWheel
		b.sendMouse(in)
	}
	if mask&16 != 0 && prev&16 == 0 {
		var in input
		in.Type = inputMouse
		delta := int32(-120)
		in.Mi.MouseData = uint32(delta)
		in.Mi.DwFlags = mouseEventfWheel
		b.sendMouse(in)
	}
	b.pointerMask = mask &^ 24
}

func (b *windowsBackend) sendMouse(in input) { _ = b.sendInput(in) }

func (b *windowsBackend) ReadClipboard() (string, error) {
	result, _, _ := procOpenClipboard.Call(0)
	if result == 0 {
		return "", errors.New("OpenClipboard failed")
	}
	defer procCloseClipboard.Call()
	handle, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if handle == 0 {
		return "", nil
	}
	ptr, _, _ := procGlobalLock.Call(handle)
	if ptr == 0 {
		return "", errors.New("GlobalLock failed")
	}
	defer procGlobalUnlock.Call(handle)
	return windows.UTF16PtrToString((*uint16)(uintptrPointer(ptr))), nil
}

func uintptrPointer(value uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&value))
}

func (b *windowsBackend) WriteClipboard(text string) error {
	result, _, _ := procOpenClipboard.Call(0)
	if result == 0 {
		return errors.New("OpenClipboard failed")
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	encoded := utf16.Encode([]rune(text))
	encoded = append(encoded, 0)
	size := uintptr(len(encoded) * 2)
	handle, _, _ := procGlobalAlloc.Call(gmemMoveable, size)
	if handle == 0 {
		return errors.New("GlobalAlloc failed")
	}
	ptr, _, _ := procGlobalLock.Call(handle)
	if ptr == 0 {
		return errors.New("GlobalLock failed")
	}
	dest := unsafe.Slice((*uint16)(uintptrPointer(ptr)), len(encoded))
	copy(dest, encoded)
	procGlobalUnlock.Call(handle)
	opened, _, _ := procSetClipboardData.Call(cfUnicodeText, handle)
	if opened == 0 {
		return errors.New("SetClipboardData failed")
	}
	return nil
}

func (b *windowsBackend) Close() {}
