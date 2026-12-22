package viewer

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// preferences are the viewer settings persisted across launches.
type preferences struct {
	FitMode         bool   `json:"fitMode"`
	ViewOnly        bool   `json:"viewOnly"`
	ClipboardMode   string `json:"clipboardMode"`
	FullScreen      bool   `json:"fullScreen"`
	AutoHideToolbar bool   `json:"autoHideToolbar"`
}

func defaultPreferences() preferences {
	return preferences{
		FitMode:         true,
		ClipboardMode:   "both",
		AutoHideToolbar: true,
	}
}

func preferencesPath() string {
	if configured := strings.TrimSpace(os.Getenv("GOVNC_PREFS_FILE")); configured != "" {
		return configured
	}
	dir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "govnc", "preferences.json")
}

func validClipboardMode(mode string) bool {
	switch mode {
	case "both", "send", "receive", "off":
		return true
	default:
		return false
	}
}

func loadPreferences(path string) preferences {
	prefs := defaultPreferences()
	if strings.TrimSpace(path) == "" {
		return prefs
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return prefs
	}
	if err := json.Unmarshal(data, &prefs); err != nil {
		return defaultPreferences()
	}
	if !validClipboardMode(prefs.ClipboardMode) {
		prefs.ClipboardMode = "both"
	}
	return prefs
}

func savePreferences(path string, prefs preferences) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("missing preferences path")
	}
	if !validClipboardMode(prefs.ClipboardMode) {
		prefs.ClipboardMode = "both"
	}
	data, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temp := path + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(temp, path); err != nil {
		_ = os.Remove(temp)
		return err
	}
	return nil
}
