//go:build darwin

package protocol

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// Register installs a stable ~/Applications/GoVNC.app bundle and registers its
// govnc:// URL scheme with LaunchServices.
func Register(executablePath string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	target := executablePath
	if os.Getenv("GOVNC_NO_INSTALL") == "" {
		appDir := filepath.Join(home, "Applications", "GoVNC.app")
		contents := filepath.Join(appDir, "Contents")
		macOS := filepath.Join(contents, "MacOS")
		target = filepath.Join(macOS, "GoVNC")
		if err := os.MkdirAll(macOS, 0o755); err != nil {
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
		plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleName</key><string>GoVNC</string>
<key>CFBundleIdentifier</key><string>com.builtnetwork.govnc</string>
<key>CFBundleExecutable</key><string>GoVNC</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleURLTypes</key><array><dict>
<key>CFBundleURLName</key><string>OpenRMM GoVNC Remote Session</string>
<key>CFBundleURLSchemes</key><array><string>govnc</string></array>
</dict></array>
</dict></plist>
`
		if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(plist), 0o644); err != nil {
			return err
		}
		lsregister := "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
		if _, err := os.Stat(lsregister); err == nil {
			_ = exec.Command(lsregister, "-f", appDir).Run()
		}
	}
	_, _ = fmt.Fprintln(os.Stderr, "GoVNC protocol handler:", target)
	return nil
}
