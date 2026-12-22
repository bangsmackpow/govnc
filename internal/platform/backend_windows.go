//go:build windows

package platform

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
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

	keyEventfKeyUp       = 0x0002
	keyEventfUnicode     = 0x0004
	keyEventfExtendedKey = 0x0001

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
	user32                 = windows.NewLazySystemDLL("user32.dll")
	gdi32                  = windows.NewLazySystemDLL("gdi32.dll")
	kernel32               = windows.NewLazySystemDLL("kernel32.dll")
	procGetDC              = user32.NewProc("GetDC")
	procReleaseDC          = user32.NewProc("ReleaseDC")
	procGetSystemMetrics   = user32.NewProc("GetSystemMetrics")
	procSetProcessDPIAware = user32.NewProc("SetProcessDPIAware")
	procSetProcessDPICtx   = user32.NewProc("SetProcessDpiAwarenessContext")
	procSendInput          = user32.NewProc("SendInput")
	procMapVirtualKeyW     = user32.NewProc("MapVirtualKeyW")
	procVkKeyScanExW       = user32.NewProc("VkKeyScanExW")
	procGetKeyboardLayout  = user32.NewProc("GetKeyboardLayout")
	procOpenClipboard      = user32.NewProc("OpenClipboard")
	procCloseClipboard     = user32.NewProc("CloseClipboard")
	procEmptyClipboard     = user32.NewProc("EmptyClipboard")
	procGetClipboardData   = user32.NewProc("GetClipboardData")
	procSetClipboardData   = user32.NewProc("SetClipboardData")
	procCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	procCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	procGdiFlush           = gdi32.NewProc("GdiFlush")
	procSelectObject       = gdi32.NewProc("SelectObject")
	procBitBlt             = gdi32.NewProc("BitBlt")
	procDeleteObject       = gdi32.NewProc("DeleteObject")
	procDeleteDC           = gdi32.NewProc("DeleteDC")
	procGetDIBits          = gdi32.NewProc("GetDIBits")
	procGlobalAlloc        = kernel32.NewProc("GlobalAlloc")
	procGlobalLock         = kernel32.NewProc("GlobalLock")
	procGlobalUnlock       = kernel32.NewProc("GlobalUnlock")
	procGetCursorInfo      = user32.NewProc("GetCursorInfo")
	procGetIconInfo        = user32.NewProc("GetIconInfo")
	procGetObjectW         = gdi32.NewProc("GetObjectW")
	procOpenInputDesktop   = user32.NewProc("OpenInputDesktop")
	procSetThreadDesktop   = user32.NewProc("SetThreadDesktop")
	procCloseDesktop       = user32.NewProc("CloseDesktop")
	procGetUserObjectInfoW = user32.NewProc("GetUserObjectInformationW")
	procOpenEventW         = kernel32.NewProc("OpenEventW")
	procSetEvent           = kernel32.NewProc("SetEvent")
	procCloseHandle        = kernel32.NewProc("CloseHandle")
	procSendSAS            = syscall.NewLazyDLL("sas.dll").NewProc("SendSAS")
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

type heldKeyKind uint8

const (
	heldKeyUnicode heldKeyKind = iota
	heldKeyVirtual
	heldKeyShortcut
)

type heldKey struct {
	kind      heldKeyKind
	vk        uint16
	extended  bool
	units     []uint16
	autoShift bool
	autoCtrl  bool
	autoAlt   bool
	autoSuper bool
}

type windowsBackend struct {
	mu               sync.Mutex
	clipboardMu      sync.Mutex
	width            int
	height           int
	pointerMask      byte
	secureDesktop    bool
	modifiers        map[uint16]bool
	heldKeys         map[uint32]heldKey
	sasEvent         string
	suppressDeleteUp bool
	cursorKey        uintptr
	cursor           *CursorImage
	cursorLoaded     bool
}

type cursorInfo struct {
	Size    uint32
	Flags   uint32
	HCursor uintptr
	ScreenX int32
	ScreenY int32
}

type iconInfo struct {
	IsIcon   int32
	HotspotX int32
	HotspotY int32
	Mask     uintptr
	Color    uintptr
}

type bitmap struct {
	Type       int32
	Width      int32
	Height     int32
	WidthBytes int32
	Planes     uint16
	BitsPixel  uint16
	Bits       uintptr
}

// enableDPIAwareness makes screen metrics, GDI capture, and SendInput absolute
// coordinates use physical pixels on scaled Windows displays. Must run before
// any screen metrics or windows are created by the process.
func enableDPIAwareness() {
	if procSetProcessDPICtx.Find() == nil {
		// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = -4.
		if ok, _, _ := procSetProcessDPICtx.Call(^uintptr(3)); ok != 0 {
			return
		}
	}
	_, _, _ = procSetProcessDPIAware.Call()
}

func Open() (Backend, error) {
	enableDPIAwareness()
	width, _, _ := procGetSystemMetrics.Call(smCxScreen)
	height, _, _ := procGetSystemMetrics.Call(smCyScreen)
	if width == 0 || height == 0 {
		return nil, errors.New("no interactive Windows desktop is available")
	}
	return &windowsBackend{
		width:     int(width),
		height:    int(height),
		modifiers: map[uint16]bool{},
		heldKeys:  map[uint32]heldKey{},
		sasEvent:  strings.TrimSpace(os.Getenv("GOVNC_SAS_EVENT")),
	}, nil
}

func (b *windowsBackend) IsSecureDesktop() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.secureDesktop
}

// ensureDesktopLocked follows the current input desktop (Default, Winlogon,
// or a UAC secure desktop) for the calling thread. Caller must hold b.mu.
func (b *windowsBackend) ensureDesktopLocked() string {
	desktop, _, _ := procOpenInputDesktop.Call(0, 0, 0x02000000) // DESKTOP_MAXIMUM_ALLOWED
	if desktop == 0 {
		return ""
	}
	defer procCloseDesktop.Call(desktop)
	buffer := make([]uint16, 256)
	var needed uint32
	ok, _, _ := procGetUserObjectInfoW.Call(desktop, 2, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)*2), uintptr(unsafe.Pointer(&needed)))
	name := "Default"
	if ok != 0 {
		name = windows.UTF16ToString(buffer)
	}
	_, _, _ = procSetThreadDesktop.Call(desktop)
	b.secureDesktop = !strings.EqualFold(name, "Default")
	return name
}

func (b *windowsBackend) Capture() (*image.RGBA, error) {
	// SetThreadDesktop is per OS thread; keep this goroutine pinned so the
	// desktop selected below is still active for GDI calls.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureDesktopLocked()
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
	// Capture straight into a top-down 32-bpp DIB section. Calling GetDIBits on
	// a bitmap that is still selected into a DC is unsupported and fails on
	// some Windows builds/drivers with "The operation completed successfully";
	// a DIB section gives us the pixels directly without that extra copy.
	bmi := bitmapInfoHeader{
		Size:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		Width:       int32(width),
		Height:      -int32(height), // top-down
		Planes:      1,
		BitCount:    32,
		Compression: 0, // BI_RGB
		SizeImage:   uint32(width * height * 4),
	}
	var dibBits unsafe.Pointer
	bitmap, _, callErr := procCreateDIBSection.Call(
		screenDC,
		uintptr(unsafe.Pointer(&bmi)),
		dibRgbColors,
		uintptr(unsafe.Pointer(&dibBits)),
		0,
		0,
	)
	if bitmap == 0 || dibBits == nil {
		return nil, fmt.Errorf("CreateDIBSection failed: %v", callErr)
	}
	defer procDeleteObject.Call(bitmap)
	old, _, _ := procSelectObject.Call(memDC, bitmap)
	if old == 0 || old == ^uintptr(0) {
		return nil, errors.New("SelectObject failed for capture bitmap")
	}
	defer procSelectObject.Call(memDC, old)
	result, _, callErr := procBitBlt.Call(memDC, 0, 0, uintptr(width), uintptr(height), screenDC, 0, 0, srcCopy|captureBlt)
	if result == 0 {
		return nil, fmt.Errorf("BitBlt failed: %v", callErr)
	}
	// GDI may batch BitBlt; flush before reading the DIB memory.
	procGdiFlush.Call()
	buffer := unsafe.Slice((*byte)(dibBits), width*height*4)
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for i := 0; i+3 < len(buffer); i += 4 {
		img.Pix[i] = buffer[i+2]
		img.Pix[i+1] = buffer[i+1]
		img.Pix[i+2] = buffer[i]
		img.Pix[i+3] = 255
	}
	return img, nil
}

func (b *windowsBackend) Cursor() *CursorImage {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureDesktopLocked()
	const cursorShowing = 0x0001
	info := cursorInfo{Size: uint32(unsafe.Sizeof(cursorInfo{}))}
	ok, _, _ := procGetCursorInfo.Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return b.cursor
	}
	showing := info.Flags&cursorShowing != 0 && info.HCursor != 0
	if !showing {
		if b.cursorLoaded && b.cursorKey == 0 {
			return b.cursor
		}
		b.cursorKey = 0
		b.cursorLoaded = true
		b.cursor = &CursorImage{}
		return b.cursor
	}
	if b.cursorLoaded && b.cursorKey == info.HCursor && b.cursor != nil {
		return b.cursor
	}
	cursor := captureColorCursor(info.HCursor)
	if cursor == nil {
		return b.cursor
	}
	b.cursor = cursor
	b.cursorKey = info.HCursor
	b.cursorLoaded = true
	return b.cursor
}

func captureColorCursor(handle uintptr) *CursorImage {
	var icon iconInfo
	ok, _, _ := procGetIconInfo.Call(handle, uintptr(unsafe.Pointer(&icon)))
	if ok == 0 {
		return nil
	}
	if icon.Mask != 0 {
		defer procDeleteObject.Call(icon.Mask)
	}
	if icon.Color != 0 {
		defer procDeleteObject.Call(icon.Color)
		return captureColorShape(icon)
	}
	if icon.Mask != 0 {
		return captureMonochromeShape(icon)
	}
	return nil
}

func readDIBits(bmp uintptr, width, height int, bitCount uint16) ([]byte, bool) {
	if width <= 0 || height <= 0 {
		return nil, false
	}
	stride := ((width*int(bitCount) + 31) / 32) * 4
	if stride <= 0 || width > 256 || height > 512 {
		return nil, false
	}
	bits := make([]byte, stride*height)
	header := bitmapInfoHeader{
		Size:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		Width:       int32(width),
		Height:      -int32(height),
		Planes:      1,
		BitCount:    bitCount,
		Compression: 0,
		SizeImage:   uint32(len(bits)),
	}
	dc, _, _ := procGetDC.Call(0)
	if dc == 0 {
		return nil, false
	}
	lines, _, _ := procGetDIBits.Call(dc, bmp, 0, uintptr(height), uintptr(unsafe.Pointer(&bits[0])), uintptr(unsafe.Pointer(&header)), 0)
	procReleaseDC.Call(0, dc)
	if lines != uintptr(height) {
		return nil, false
	}
	return bits, true
}

func captureColorShape(icon iconInfo) *CursorImage {
	var bmp bitmap
	if n, _, _ := procGetObjectW.Call(icon.Color, unsafe.Sizeof(bmp), uintptr(unsafe.Pointer(&bmp))); n == 0 {
		return nil
	}
	width, height := int(bmp.Width), int(bmp.Height)
	if width <= 0 || height <= 0 || width > 256 || height > 256 {
		return nil
	}
	pixels, ok := readDIBits(icon.Color, width, height, 32)
	if !ok {
		return nil
	}
	hasAlpha := false
	for i := 3; i < len(pixels); i += 4 {
		if pixels[i] != 0 {
			hasAlpha = true
			break
		}
	}
	var andMask []byte
	andStride := ((width + 31) / 32) * 4
	if icon.Mask != 0 {
		var maskBmp bitmap
		if n, _, _ := procGetObjectW.Call(icon.Mask, unsafe.Sizeof(maskBmp), uintptr(unsafe.Pointer(&maskBmp))); n != 0 && int(maskBmp.Height) >= height {
			if decoded, ok := readDIBits(icon.Mask, width, height, 1); ok {
				andMask = decoded
			}
		}
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			p := (y*width + x) * 4
			transparent := false
			if hasAlpha {
				transparent = pixels[p+3] == 0
			} else if andMask != nil {
				transparent = andMask[y*andStride+(x>>3)]&(0x80>>(uint(x)&7)) != 0
			}
			alpha := byte(255)
			if transparent {
				alpha = 0
			}
			img.SetRGBA(x, y, color.RGBA{R: pixels[p+2], G: pixels[p+1], B: pixels[p], A: alpha})
		}
	}
	hotX := clamp(int(icon.HotspotX), 0, width-1)
	hotY := clamp(int(icon.HotspotY), 0, height-1)
	return &CursorImage{HotspotX: hotX, HotspotY: hotY, Width: width, Height: height, Image: img}
}

func captureMonochromeShape(icon iconInfo) *CursorImage {
	var bmp bitmap
	if n, _, _ := procGetObjectW.Call(icon.Mask, unsafe.Sizeof(bmp), uintptr(unsafe.Pointer(&bmp))); n == 0 {
		return nil
	}
	width, fullHeight := int(bmp.Width), int(bmp.Height)
	height := fullHeight / 2
	if width <= 0 || height <= 0 || fullHeight != height*2 || width > 256 || height > 256 {
		return nil
	}
	bits, ok := readDIBits(icon.Mask, width, fullHeight, 1)
	if !ok {
		return nil
	}
	stride := ((width + 31) / 32) * 4
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			andBit := bits[y*stride+(x>>3)]&(0x80>>(uint(x)&7)) != 0
			xorBit := bits[(height+y)*stride+(x>>3)]&(0x80>>(uint(x)&7)) != 0
			opaque := !andBit
			alpha := byte(0)
			if opaque {
				alpha = 255
			}
			value := byte(0)
			if xorBit {
				value = 255
			}
			img.SetRGBA(x, y, color.RGBA{R: value, G: value, B: value, A: alpha})
		}
	}
	hotX := clamp(int(icon.HotspotX), 0, width-1)
	hotY := clamp(int(icon.HotspotY), 0, height-1)
	return &CursorImage{HotspotX: hotX, HotspotY: hotY, Width: width, Height: height, Image: img}
}

func clamp(value, low, high int) int {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

func (b *windowsBackend) sendInput(in input) error {
	size := unsafe.Sizeof(in)
	result, _, callErr := procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), size)
	if result == 0 {
		return fmt.Errorf("SendInput failed: %v", callErr)
	}
	return nil
}

func specialKeyForKeysym(keysym uint32) (uint16, bool, bool) {
	switch keysym {
	case 0xFF08:
		return 0x08, false, true // BackSpace
	case 0xFF09:
		return 0x09, false, true // Tab
	case 0xFF0D:
		return 0x0D, false, true // Return
	case 0xFF13:
		return 0x13, false, true // Pause
	case 0xFF14:
		return 0x91, false, true // Scroll_Lock
	case 0xFF1B:
		return 0x1B, false, true // Escape
	case 0xFF50:
		return 0x24, true, true // Home
	case 0xFF51:
		return 0x25, true, true // Left
	case 0xFF52:
		return 0x26, true, true // Up
	case 0xFF53:
		return 0x27, true, true // Right
	case 0xFF54:
		return 0x28, true, true // Down
	case 0xFF55:
		return 0x21, true, true // Page_Up
	case 0xFF56:
		return 0x22, true, true // Page_Down
	case 0xFF57:
		return 0x23, true, true // End
	case 0xFF61:
		return 0x2C, true, true // Print
	case 0xFF63:
		return 0x2D, true, true // Insert
	case 0xFF67:
		return 0x5D, true, true // Menu
	case 0xFF6A:
		return 0x2F, false, true // Help
	case 0xFF7F:
		return 0x90, false, true // Num_Lock
	case 0xFF8D:
		return 0x0D, true, true // KP_Enter
	case 0xFFAA:
		return 0x6A, false, true // KP_Multiply
	case 0xFFAB:
		return 0x6B, false, true // KP_Add
	case 0xFFAC:
		return 0x6C, false, true // KP_Separator
	case 0xFFAD:
		return 0x6D, false, true // KP_Subtract
	case 0xFFAE:
		return 0x6E, false, true // KP_Decimal
	case 0xFFAF:
		return 0x6F, true, true // KP_Divide
	case 0xFFFF:
		return 0x2E, true, true // Delete
	case 0xFFE1:
		return 0x10, false, true // Shift_L
	case 0xFFE2:
		return 0xA1, false, true // Shift_R
	case 0xFFE3:
		return 0x11, false, true // Control_L
	case 0xFFE4:
		return 0xA3, true, true // Control_R
	case 0xFFE5:
		return 0x14, false, true // Caps_Lock
	case 0xFFE7:
		return 0x5B, true, true // Meta_L
	case 0xFFE8:
		return 0x5C, true, true // Meta_R
	case 0xFFE9:
		return 0x12, false, true // Alt_L
	case 0xFFEA:
		return 0xA5, true, true // Alt_R
	case 0xFFEB:
		return 0x5B, true, true // Super_L
	case 0xFFEC:
		return 0x5C, true, true // Super_R
	}
	if keysym >= 0xFFB0 && keysym <= 0xFFB9 { // KP_0 .. KP_9
		return uint16(0x60 + (keysym - 0xFFB0)), false, true
	}
	if keysym >= 0xFFBE && keysym <= 0xFFD7 { // F1 .. F24
		return uint16(0x70 + (keysym - 0xFFBE)), false, true
	}
	return 0, false, false
}

// keysymToUTF16 converts printable and Unicode keysyms into the UTF-16 code
// units expected by KEYEVENTF_UNICODE. Characters outside Latin-1 use the
// X11 0x01000000 | codepoint convention.
func keysymToUTF16(keysym uint32) ([]uint16, bool) {
	var r rune
	switch {
	case keysym >= 0x01000000 && keysym <= 0x0110FFFF:
		r = rune(keysym - 0x01000000)
		if r > 0x10FFFF || (r >= 0xD800 && r <= 0xDFFF) {
			return nil, false
		}
	case keysym >= 0x80 && keysym <= 0xFF:
		r = rune(keysym)
	case keysym >= 0x20 && keysym <= 0x7E:
		r = rune(keysym)
	default:
		return nil, false
	}
	if r < 0x10000 {
		return []uint16{uint16(r)}, true
	}
	hi, lo := utf16.EncodeRune(r)
	return []uint16{uint16(hi), uint16(lo)}, true
}

func isModifierVK(vk uint16) bool {
	switch vk {
	case 0x10, 0x11, 0x12, 0xA0, 0xA1, 0xA2, 0xA3, 0xA4, 0xA5, 0x5B, 0x5C:
		return true
	}
	return false
}

func isSasModifierVK(vk uint16) bool {
	switch vk {
	case 0x11, 0x12, 0xA2, 0xA3, 0xA4, 0xA5:
		return true
	}
	return false
}

func modifierVKExtended(vk uint16) bool {
	switch vk {
	case 0xA3, 0xA5, 0x5B, 0x5C:
		return true
	}
	return false
}

func (b *windowsBackend) anyModifierDown(vks ...uint16) bool {
	for _, vk := range vks {
		if b.modifiers[vk] {
			return true
		}
	}
	return false
}

func (b *windowsBackend) shiftDown() bool {
	return b.anyModifierDown(0x10, 0xA0, 0xA1)
}

func (b *windowsBackend) ctrlDown() bool {
	return b.anyModifierDown(0x11, 0xA2, 0xA3)
}

func (b *windowsBackend) altDown() bool {
	return b.anyModifierDown(0x12, 0xA4, 0xA5)
}

func (b *windowsBackend) superDown() bool {
	return b.anyModifierDown(0x5B, 0x5C)
}

func (b *windowsBackend) shortcutModifierDown() bool {
	return b.ctrlDown() || b.altDown() || b.superDown()
}

func (b *windowsBackend) ctrlAltDown() bool {
	return b.ctrlDown() && b.altDown()
}

func (b *windowsBackend) requestSAS() {
	eventName := b.sasEvent
	if eventName == "" {
		eventName = `Global\OpenRMM-GoVNC-SAS`
	}
	namePtr, err := windows.UTF16PtrFromString(eventName)
	if err == nil {
		handle, _, _ := procOpenEventW.Call(0x0002, 0, uintptr(unsafe.Pointer(namePtr)))
		if handle != 0 {
			signaled, _, _ := procSetEvent.Call(handle)
			procCloseHandle.Call(handle)
			if signaled != 0 {
				return
			}
		}
	}
	_, _, _ = procSendSAS.Call(0)
}

func (b *windowsBackend) sendVirtualKey(vk uint16, extended, down bool) {
	var in input
	in.Type = inputKeyboard
	key := (*keyboardInput)(unsafe.Pointer(&in.Mi))
	scan, _, _ := procMapVirtualKeyW.Call(uintptr(vk), 0)
	key.WVk = vk
	key.WScan = uint16(scan)
	flags := uint32(0)
	if extended {
		flags |= keyEventfExtendedKey
	}
	if !down {
		flags |= keyEventfKeyUp
	}
	key.DwFlags = flags
	_ = b.sendInput(in)
}

func (b *windowsBackend) sendUnicodeUnit(unit uint16, down bool) {
	var in input
	in.Type = inputKeyboard
	key := (*keyboardInput)(unsafe.Pointer(&in.Mi))
	key.WVk = 0
	key.WScan = unit
	flags := uint32(keyEventfUnicode)
	if !down {
		flags |= keyEventfKeyUp
	}
	key.DwFlags = flags
	_ = b.sendInput(in)
}

func (b *windowsBackend) sendUnicodeUnits(units []uint16, down bool) {
	if down {
		for _, unit := range units {
			b.sendUnicodeUnit(unit, true)
		}
		return
	}
	for i := len(units) - 1; i >= 0; i-- {
		b.sendUnicodeUnit(units[i], false)
	}
}

func (b *windowsBackend) beginShortcutKey(keysym uint32) (heldKey, bool) {
	ch := uint16(keysym)
	layout, _, _ := procGetKeyboardLayout.Call(0)
	raw, _, _ := procVkKeyScanExW.Call(uintptr(ch), layout)
	scan := int16(uint16(raw))
	if scan == -1 {
		return heldKey{}, false
	}
	vk := uint16(uint16(scan) & 0xFF)
	if vk == 0 {
		return heldKey{}, false
	}
	modifiers := byte((uint16(scan) >> 8) & 0xFF)
	state := heldKey{kind: heldKeyShortcut, vk: vk}
	if modifiers&1 != 0 && !b.shiftDown() {
		b.sendVirtualKey(0x10, false, true)
		state.autoShift = true
	}
	if modifiers&2 != 0 && !b.ctrlDown() {
		b.sendVirtualKey(0x11, false, true)
		state.autoCtrl = true
	}
	if modifiers&4 != 0 && !b.altDown() {
		b.sendVirtualKey(0x12, false, true)
		state.autoAlt = true
	}
	return state, true
}

func (b *windowsBackend) releaseHeldKey(keysym uint32, state heldKey) {
	switch state.kind {
	case heldKeyShortcut:
		b.sendVirtualKey(state.vk, state.extended, false)
		if state.autoAlt && !b.altDown() {
			b.sendVirtualKey(0x12, false, false)
		}
		if state.autoCtrl && !b.ctrlDown() {
			b.sendVirtualKey(0x11, false, false)
		}
		if state.autoShift && !b.shiftDown() {
			b.sendVirtualKey(0x10, false, false)
		}
	case heldKeyVirtual:
		b.sendVirtualKey(state.vk, state.extended, false)
	case heldKeyUnicode:
		b.sendUnicodeUnits(state.units, false)
	}
	delete(b.heldKeys, keysym)
}

func (b *windowsBackend) InjectKey(keysym uint32, down bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureDesktopLocked()

	if vk, extended, isSpecial := specialKeyForKeysym(keysym); isSpecial {
		if keysym == 0xFFFF {
			if down && b.ctrlAltDown() {
				// Release held Ctrl/Alt modifiers before requesting the secure
				// attention sequence so the local desktop does not keep them latched.
				for held := range b.modifiers {
					if isSasModifierVK(held) {
						b.sendVirtualKey(held, modifierVKExtended(held), false)
					}
				}
				b.modifiers = map[uint16]bool{}
				b.suppressDeleteUp = true
				b.requestSAS()
				return
			}
			if !down && b.suppressDeleteUp {
				b.suppressDeleteUp = false
				return
			}
		}
		if isModifierVK(vk) {
			if down {
				if b.modifiers[vk] {
					return
				}
				b.modifiers[vk] = true
			} else {
				if !b.modifiers[vk] {
					return
				}
				delete(b.modifiers, vk)
			}
		}
		b.sendVirtualKey(vk, extended, down)
		return
	}

	if !down {
		if state, ok := b.heldKeys[keysym]; ok {
			b.releaseHeldKey(keysym, state)
			return
		}
		if units, ok := keysymToUTF16(keysym); ok && !b.shortcutModifierDown() {
			b.sendUnicodeUnits(units, false)
		}
		return
	}

	if state, exists := b.heldKeys[keysym]; exists {
		switch state.kind {
		case heldKeyShortcut:
			b.sendVirtualKey(state.vk, state.extended, true)
		case heldKeyVirtual:
			b.sendVirtualKey(state.vk, state.extended, true)
		case heldKeyUnicode:
			b.sendUnicodeUnits(state.units, true)
		}
		return
	}

	if keysym >= 0x20 && keysym <= 0x7E && b.shortcutModifierDown() {
		if state, ok := b.beginShortcutKey(keysym); ok {
			b.heldKeys[keysym] = state
			b.sendVirtualKey(state.vk, state.extended, true)
			return
		}
	}

	units, ok := keysymToUTF16(keysym)
	if !ok {
		return
	}
	b.heldKeys[keysym] = heldKey{kind: heldKeyUnicode, units: units}
	b.sendUnicodeUnits(units, true)
}

func (b *windowsBackend) InjectPointer(mask byte, x, y int) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureDesktopLocked()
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
	b.clipboardMu.Lock()
	defer b.clipboardMu.Unlock()
	if b.IsSecureDesktop() {
		return "", nil
	}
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
	b.clipboardMu.Lock()
	defer b.clipboardMu.Unlock()
	if b.IsSecureDesktop() {
		return nil
	}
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
