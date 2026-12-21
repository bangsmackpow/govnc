package viewer

import "strings"

const maxViewerClipboard = 1024 * 1024

// normalizeClipboard standardizes line endings so local and remote clipboard
// text can be compared reliably across platforms.
func normalizeClipboard(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.ReplaceAll(text, "\r", "\n")
}

func cycleClipboardMode(current string) string {
	switch current {
	case "both":
		return "send"
	case "send":
		return "receive"
	case "receive":
		return "off"
	default:
		return "both"
	}
}

func clipboardAllowsSend(mode string) bool {
	return mode == "" || mode == "both" || mode == "send"
}

func clipboardAllowsReceive(mode string) bool {
	return mode == "" || mode == "both" || mode == "receive"
}
