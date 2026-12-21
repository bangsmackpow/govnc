//go:build linux

package protocol

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Register installs a stable per-user viewer binary and registers a desktop
// x-scheme-handler/govnc entry.
func Register(executablePath string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	target := executablePath
	if os.Getenv("GOVNC_NO_INSTALL") == "" {
		dir := filepath.Join(home, ".local", "share", "OpenRMM")
		target = filepath.Join(dir, "GoVNC")
		if full, err := filepath.Abs(executablePath); err == nil {
			executablePath = full
		}
		if !samePath(executablePath, target) {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			data, err := os.ReadFile(executablePath)
			if err != nil {
				return err
			}
			if existing, err := os.ReadFile(target); err != nil || string(existing) != string(data) {
				if err := os.WriteFile(target, data, 0o755); err != nil {
					return err
				}
			}
		}
	}
	appsDir := filepath.Join(home, ".local", "share", "applications")
	if err := os.MkdirAll(appsDir, 0o755); err != nil {
		return err
	}
	desktop := strings.Join([]string{
		"[Desktop Entry]",
		"Type=Application",
		"Name=GoVNC",
		"Comment=OpenRMM VNC viewer",
		"Exec=" + quoteDesktopExec(target) + " %u",
		"Terminal=false",
		"Categories=Network;RemoteAccess;",
		"MimeType=x-scheme-handler/govnc;",
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(appsDir, "openrmm-govnc.desktop"), []byte(desktop), 0o644); err != nil {
		return err
	}
	_ = exec.Command("update-desktop-database", appsDir).Run()
	_ = exec.Command("xdg-mime", "default", "openrmm-govnc.desktop", "x-scheme-handler/govnc").Run()
	return nil
}

func samePath(left, right string) bool {
	a, errA := filepath.Abs(left)
	b, errB := filepath.Abs(right)
	return errA == nil && errB == nil && filepath.Clean(a) == filepath.Clean(b)
}

func quoteDesktopExec(path string) string {
	if !strings.ContainsAny(path, " \t\"'\\") {
		return path
	}
	return `"` + strings.ReplaceAll(strings.ReplaceAll(path, `\`, `\\`), `"`, `\"`) + `"`
}
