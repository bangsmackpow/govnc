package viewer

type sendKeyShortcut struct {
	Label   string
	Keysyms []uint32
}

// sendKeyShortcuts are common remote key combinations that a local OS may
// intercept before the Gio key event reaches the viewer.
var sendKeyShortcuts = []sendKeyShortcut{
	{Label: "Ctrl+Alt+Del", Keysyms: []uint32{0xFFE3, 0xFFE9, 0xFFFF}},
	{Label: "Alt+Tab", Keysyms: []uint32{0xFFE9, 0xFF09}},
	{Label: "Ctrl+Esc", Keysyms: []uint32{0xFFE3, 0xFF1B}},
	{Label: "Alt+F4", Keysyms: []uint32{0xFFE9, 0xFFC1}},
	{Label: "Ctrl+Shift+Esc", Keysyms: []uint32{0xFFE3, 0xFFE1, 0xFF1B}},
	{Label: "Windows key", Keysyms: []uint32{0xFFEB}},
}

func sendKeySequence(send func(keysym uint32, down bool) error, keysyms []uint32) error {
	for _, keysym := range keysyms {
		if err := send(keysym, true); err != nil {
			return err
		}
	}
	for i := len(keysyms) - 1; i >= 0; i-- {
		if err := send(keysyms[i], false); err != nil {
			return err
		}
	}
	return nil
}
