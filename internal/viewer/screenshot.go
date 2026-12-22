package viewer

import (
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func defaultScreenshotDir() string {
	if configured := strings.TrimSpace(os.Getenv("GOVNC_SCREENSHOT_DIR")); configured != "" {
		return configured
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return filepath.Join(os.TempDir(), "GoVNC")
	}
	return filepath.Join(home, "Pictures", "GoVNC")
}

func sanitizeFilePart(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "session"
	}
	var builder strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			builder.WriteRune(r)
		default:
			builder.WriteByte('_')
		}
	}
	out := strings.Trim(builder.String(), "._-")
	if out == "" {
		out = "session"
	}
	if len(out) > 48 {
		out = out[:48]
	}
	return out
}

func screenshotFilename(host string, port int, desktopName string, now time.Time) string {
	label := strings.TrimSpace(host)
	if label == "" {
		label = strings.TrimSpace(desktopName)
	}
	label = sanitizeFilePart(label)
	if strings.TrimSpace(host) != "" && port > 0 {
		label = fmt.Sprintf("%s_%d", label, port)
	}
	return fmt.Sprintf("GoVNC_%s_%s_%03d.png", label, now.Format("20060102_150405"), now.Nanosecond()/1_000_000)
}

func openScreenshotsFolder() error {
	dir := strings.TrimSpace(defaultScreenshotDir())
	if dir == "" {
		return errors.New("screenshot folder is unavailable")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer.exe", dir)
	case "darwin":
		cmd = exec.Command("open", dir)
	default:
		cmd = exec.Command("xdg-open", dir)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// writeScreenshotPNG atomically writes a native-resolution PNG screenshot.
func writeScreenshotPNG(img image.Image, dir, filename string) (string, error) {
	if img == nil || img.Bounds().Empty() {
		return "", errors.New("no remote frame is available to save")
	}
	dir = strings.TrimSpace(dir)
	if dir == "" {
		dir = defaultScreenshotDir()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create screenshot directory: %w", err)
	}
	filename = filepath.Base(filename)
	if filename == "." || filename == string(filepath.Separator) || filename == "" {
		return "", errors.New("invalid screenshot filename")
	}
	target := filepath.Join(dir, filename)
	temp := target + ".tmp"
	file, err := os.OpenFile(temp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", fmt.Errorf("create screenshot: %w", err)
	}
	encodeErr := png.Encode(file, img)
	closeErr := file.Close()
	if encodeErr != nil {
		_ = os.Remove(temp)
		return "", fmt.Errorf("encode screenshot PNG: %w", encodeErr)
	}
	if closeErr != nil {
		_ = os.Remove(temp)
		return "", fmt.Errorf("close screenshot: %w", closeErr)
	}
	if err := os.Rename(temp, target); err != nil {
		_ = os.Remove(temp)
		return "", fmt.Errorf("save screenshot: %w", err)
	}
	return target, nil
}
