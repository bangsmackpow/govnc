package viewer

import "gioui.org/io/key"

func isShortcutModifier(mods key.Modifiers) bool {
	return mods&(key.ModCtrl|key.ModAlt|key.ModSuper|key.ModCommand) != 0
}

// shiftedUSChar returns the character produced by holding Shift on a US
// keyboard for keys whose Gio name is the unshifted character. Windows reports
// digit and OEM keys by their virtual key (unshifted) plus ModShift, whereas
// X11/macOS name shifted symbols directly.
func shiftedUSChar(r rune) (rune, bool) {
	switch r {
	case '1':
		return '!', true
	case '2':
		return '@', true
	case '3':
		return '#', true
	case '4':
		return '$', true
	case '5':
		return '%', true
	case '6':
		return '^', true
	case '7':
		return '&', true
	case '8':
		return '*', true
	case '9':
		return '(', true
	case '0':
		return ')', true
	case '-':
		return '_', true
	case '=':
		return '+', true
	case '[':
		return '{', true
	case ']':
		return '}', true
	case '\\':
		return '|', true
	case ';':
		return ':', true
	case '\'':
		return '"', true
	case ',':
		return '<', true
	case '.':
		return '>', true
	case '/':
		return '?', true
	case '`':
		return '~', true
	}
	return r, false
}

func unshiftedUSChar(r rune) rune {
	switch r {
	case '!':
		return '1'
	case '@':
		return '2'
	case '#':
		return '3'
	case '$':
		return '4'
	case '%':
		return '5'
	case '^':
		return '6'
	case '&':
		return '7'
	case '*':
		return '8'
	case '(':
		return '9'
	case ')':
		return '0'
	case '_':
		return '-'
	case '+':
		return '='
	case '{':
		return '['
	case '}':
		return ']'
	case '|':
		return '\\'
	case ':':
		return ';'
	case '"':
		return '\''
	case '<':
		return ','
	case '>':
		return '.'
	case '?':
		return '/'
	case '~':
		return '`'
	}
	return r
}

func runeToKeysym(r rune) uint32 {
	if r <= 0xFF {
		return uint32(r)
	}
	return 0x01000000 | uint32(r)
}

// translateKeyEvent converts a Gio key event into the X11 keysym that is sent
// over RFB. Gio reports letters using their upper-case name on every platform
// and expects the viewer to consult ModShift; Windows additionally reports OEM
// keys as their unshifted virtual-key character (for example "+" for the '='
// key) and leaves Shift handling to the application.
func translateKeyEvent(ev key.Event, goos string) (uint32, bool) {
	if keysym, ok := specialKeyNameToKeysym(ev.Name); ok {
		return keysym, true
	}
	runes := []rune(string(ev.Name))
	if len(runes) != 1 {
		return 0, false
	}
	r := runes[0]
	if r == '\n' || r == '\r' {
		return 0xFF0D, true
	}
	if r == '\t' {
		return 0xFF09, true
	}

	shortcut := isShortcutModifier(ev.Modifiers)
	shift := ev.Modifiers.Contain(key.ModShift)
	windows := goos == "windows"

	// Letters always carry an upper-case key name; translate them back to the
	// base keysym for typing and shortcuts, and apply Shift for plain typing.
	if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
		base := r
		if base >= 'A' && base <= 'Z' {
			base += 'a' - 'A'
		}
		if !shortcut && shift {
			return uint32(base - ('a' - 'A')), true
		}
		return uint32(base), true
	}

	if r < 0x20 || r == 0x7F {
		return 0, false
	}

	base := r
	if windows && base == '+' {
		// Gio's Windows backend maps VK_OEM_PLUS to "+" regardless of Shift.
		base = '='
	}
	if shortcut {
		base = unshiftedUSChar(base)
		return runeToKeysym(base), true
	}
	if windows {
		if shift {
			if shifted, ok := shiftedUSChar(base); ok {
				return runeToKeysym(shifted), true
			}
		}
		return runeToKeysym(base), true
	}
	// X11 and macOS already include Shift in non-letter printable key names.
	return runeToKeysym(r), true
}

// allModifiers is the set of Gio modifiers that the canvas wants to receive.
const allModifiers = key.ModCtrl | key.ModCommand | key.ModShift | key.ModAlt | key.ModSuper
