//go:build windows

package protocol

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

// Register installs a stable per-user copy of the viewer and registers the
// govnc:// URL handler in HKCU, matching the legacy Windows viewer.
func Register(executablePath string) error {
	target := executablePath
	if os.Getenv("GOVNC_NO_INSTALL") == "" {
		local := os.Getenv("LOCALAPPDATA")
		if local == "" {
			if dir, err := os.UserCacheDir(); err == nil {
				local = dir
			}
		}
		if local != "" {
			dir := filepath.Join(local, "OpenRMM")
			candidate := filepath.Join(dir, "GoVNC.exe")
			if !samePath(executablePath, candidate) {
				full, err := filepath.Abs(executablePath)
				if err == nil {
					executablePath = full
				}
				if err := os.MkdirAll(dir, 0o755); err == nil {
					if err := copyIfChanged(executablePath, candidate); err == nil {
						target = candidate
					}
				}
			}
		}
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\govnc`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	if err := key.SetStringValue("", "URL:GoVNC Remote Session"); err != nil {
		return err
	}
	if err := key.SetStringValue("URL Protocol", ""); err != nil {
		return err
	}
	command, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\govnc\shell\open\command`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer command.Close()
	return command.SetStringValue("", `"`+target+`" "%1"`)
}

func samePath(left, right string) bool {
	a, errA := filepath.Abs(left)
	b, errB := filepath.Abs(right)
	return errA == nil && errB == nil && filepath.Clean(a) == filepath.Clean(b)
}

func copyIfChanged(source, target string) error {
	src, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	if dst, err := os.ReadFile(target); err == nil && string(dst) == string(src) {
		return nil
	}
	return os.WriteFile(target, src, 0o755)
}
