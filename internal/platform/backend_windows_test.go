//go:build windows

package platform

import (
	"os"
	"reflect"
	"testing"
	"time"
)

func TestWindowsSpecialKeyMapping(t *testing.T) {
	cases := []struct {
		name     string
		keysym   uint32
		wantVK   uint16
		extended bool
		ok       bool
	}{
		{"backspace", 0xFF08, 0x08, false, true},
		{"tab", 0xFF09, 0x09, false, true},
		{"return", 0xFF0D, 0x0D, false, true},
		{"delete", 0xFFFF, 0x2E, true, true},
		{"insert", 0xFF63, 0x2D, true, true},
		{"home", 0xFF50, 0x24, true, true},
		{"left", 0xFF51, 0x25, true, true},
		{"up", 0xFF52, 0x26, true, true},
		{"right", 0xFF53, 0x27, true, true},
		{"down", 0xFF54, 0x28, true, true},
		{"pageup", 0xFF55, 0x21, true, true},
		{"pagedown", 0xFF56, 0x22, true, true},
		{"end", 0xFF57, 0x23, true, true},
		{"print", 0xFF61, 0x2C, true, true},
		{"menus", 0xFF67, 0x5D, true, true},
		{"kp_enter", 0xFF8D, 0x0D, true, true},
		{"kp_0", 0xFFB0, 0x60, false, true},
		{"kp_9", 0xFFB9, 0x69, false, true},
		{"kp_divide", 0xFFAF, 0x6F, true, true},
		{"f1", 0xFFBE, 0x70, false, true},
		{"f12", 0xFFC9, 0x7B, false, true},
		{"shift_l", 0xFFE1, 0x10, false, true},
		{"shift_r", 0xFFE2, 0xA1, false, true},
		{"control_l", 0xFFE3, 0x11, false, true},
		{"control_r", 0xFFE4, 0xA3, true, true},
		{"alt_l", 0xFFE9, 0x12, false, true},
		{"alt_r", 0xFFEA, 0xA5, true, true},
		{"super_l", 0xFFEB, 0x5B, true, true},
		{"super_r", 0xFFEC, 0x5C, true, true},
		{"printable", 'a', 0, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vk, extended, ok := specialKeyForKeysym(tc.keysym)
			if vk != tc.wantVK || extended != tc.extended || ok != tc.ok {
				t.Fatalf("specialKeyForKeysym(0x%X) = (0x%X,%v,%v), want (0x%X,%v,%v)",
					tc.keysym, vk, extended, ok, tc.wantVK, tc.extended, tc.ok)
			}
		})
	}
}

func TestWindowsKeysymToUTF16(t *testing.T) {
	cases := []struct {
		name   string
		keysym uint32
		want   []uint16
		wantOK bool
	}{
		{"ascii", 'A', []uint16{'A'}, true},
		{"latin1", 0xE9, []uint16{0xE9}, true},
		{"unicode BMP", 0x01000416, []uint16{0x0416}, true},
		{"unicode astral", 0x0101F600, []uint16{0xD83D, 0xDE00}, true},
		{"control", 0x01, nil, false},
		{"invalid high", 0x00110000, nil, false},
		{"surrogate", 0x0100D800, nil, false},
		{"out of range", 0x01110000, nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := keysymToUTF16(tc.keysym)
			if ok != tc.wantOK || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("keysymToUTF16(0x%X) = (%v,%v), want (%v,%v)", tc.keysym, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestWindowsModifierHelpers(t *testing.T) {
	if !isModifierVK(0x11) || !isModifierVK(0xA3) || isModifierVK(0x41) {
		t.Fatal("isModifierVK mismatch")
	}
	if !isSasModifierVK(0x11) || !isSasModifierVK(0xA5) || isSasModifierVK(0x10) {
		t.Fatal("isSasModifierVK mismatch")
	}
	if !modifierVKExtended(0xA3) || !modifierVKExtended(0x5B) || modifierVKExtended(0x11) {
		t.Fatal("modifierVKExtended mismatch")
	}
}

func TestWindowsBackendInjectKeys(t *testing.T) {
	if os.Getenv("GOVNC_WINDOWS_INJECT_TEST") == "" {
		t.Skip("set GOVNC_WINDOWS_INJECT_TEST=1 with a focused target window to exercise live key injection")
	}
	backend, err := Open()
	if err != nil {
		t.Fatalf("Open Windows backend: %v", err)
	}
	defer backend.Close()
	sequence := []struct {
		keysym uint32
		down   bool
	}{
		{'a', true}, {'a', false},
		{0xFFE1, true}, {'A', true}, {'A', false}, {0xFFE1, false},
		{0xFFE3, true}, {'c', true}, {'c', false}, {0xFFE3, false},
		{'=', true}, {'=', false},
		{0xFF51, true}, {0xFF51, false},
	}
	for _, event := range sequence {
		backend.InjectKey(event.keysym, event.down)
		time.Sleep(15 * time.Millisecond)
	}
}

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
