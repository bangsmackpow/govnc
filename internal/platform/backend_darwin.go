//go:build darwin

package platform

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

// darwinBackend talks to the bundled ScreenCaptureKit/CGEvent/NSPasteboard
// helper over stdin/stdout using a small binary protocol. No socket is opened.
type darwinBackend struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	closed bool
}

func Open() (Backend, error) {
	helper, err := findDarwinHelper()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(helper)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("macOS helper stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("macOS helper stdout: %w", err)
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("start macOS remote desktop helper (%s): %w", helper, err)
	}
	b := &darwinBackend{cmd: cmd, stdin: stdin, stdout: stdout}
	// Verify the bundle has Screen Recording and Accessibility permissions and
	// surface an actionable reason before the agent tries to open a session.
	if err := b.verify(); err != nil {
		b.Close()
		return nil, err
	}
	return b, nil
}

func findDarwinHelper() (string, error) {
	if configured := os.Getenv("GOVNC_DARWIN_HELPER"); configured != "" {
		if info, err := os.Stat(configured); err == nil && !info.IsDir() {
			return configured, nil
		}
		return "", fmt.Errorf("GOVNC_DARWIN_HELPER does not point to an executable file: %s", configured)
	}
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(dir, "govnc-helper"),
			filepath.Join(dir, "OpenRMMRemote.app", "Contents", "MacOS", "govnc-helper"),
		)
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates,
			filepath.Join(home, "Applications", "OpenRMMRemote.app", "Contents", "MacOS", "govnc-helper"),
			filepath.Join(home, "Library", "Application Support", "OpenRMM", "OpenRMMRemote.app", "Contents", "MacOS", "govnc-helper"),
		)
	}
	candidates = append(candidates,
		"/Applications/OpenRMMRemote.app/Contents/MacOS/govnc-helper",
		"/Library/Application Support/OpenRMM/OpenRMMRemote.app/Contents/MacOS/govnc-helper",
	)
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", errors.New("macOS remote desktop helper govnc-helper was not found; install OpenRMMRemote.app (expected in ~/Applications or next to govnc-server)")
}

func (b *darwinBackend) verify() error {
	err := b.requestOK([]byte{'V'})
	if err != nil {
		return fmt.Errorf("macOS remote desktop permissions: %w", err)
	}
	return nil
}

func (b *darwinBackend) writeAll(data []byte) error {
	for len(data) > 0 {
		n, err := b.stdin.Write(data)
		if err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

func (b *darwinBackend) readExact(size int) ([]byte, error) {
	buf := make([]byte, size)
	if _, err := io.ReadFull(b.stdout, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func (b *darwinBackend) readErrorResponse() error {
	lengthData, err := b.readExact(4)
	if err != nil {
		return fmt.Errorf("read macOS helper error length: %w", err)
	}
	length := binary.BigEndian.Uint32(lengthData)
	if length > 64*1024 {
		return errors.New("macOS helper returned an oversized error message")
	}
	message, err := b.readExact(int(length))
	if err != nil {
		return fmt.Errorf("read macOS helper error: %w", err)
	}
	return errors.New(string(message))
}

func (b *darwinBackend) readStatus() error {
	status, err := b.readExact(1)
	if err != nil {
		return fmt.Errorf("macOS remote desktop helper stopped unexpectedly: %w", err)
	}
	switch status[0] {
	case 'O':
		return nil
	case 'E':
		return b.readErrorResponse()
	default:
		return fmt.Errorf("macOS remote desktop helper sent an invalid status byte %d", status[0])
	}
}

func (b *darwinBackend) requestOK(message []byte) error {
	if err := b.writeAll(message); err != nil {
		return fmt.Errorf("write macOS helper request: %w", err)
	}
	return b.readStatus()
}

func (b *darwinBackend) Capture() (*image.RGBA, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, errors.New("macOS remote desktop backend is closed")
	}
	if err := b.writeAll([]byte{'C'}); err != nil {
		return nil, fmt.Errorf("request macOS screen capture: %w", err)
	}
	if err := b.readStatus(); err != nil {
		return nil, err
	}
	dimensions, err := b.readExact(8)
	if err != nil {
		return nil, fmt.Errorf("read macOS capture dimensions: %w", err)
	}
	width := int(binary.BigEndian.Uint32(dimensions[0:4]))
	height := int(binary.BigEndian.Uint32(dimensions[4:8]))
	if width < 1 || height < 1 || width > 16384 || height > 16384 || width*height > 64*1024*1024 {
		return nil, fmt.Errorf("macOS helper returned unsupported capture dimensions %dx%d", width, height)
	}
	pixels, err := b.readExact(width * height * 4)
	if err != nil {
		return nil, fmt.Errorf("read macOS capture pixels: %w", err)
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	copy(img.Pix, pixels)
	return img, nil
}

func (b *darwinBackend) Cursor() *CursorImage { return nil }

func (b *darwinBackend) InjectKey(keysym uint32, down bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	var message [6]byte
	message[0] = 'K'
	if down {
		message[1] = 1
	}
	binary.BigEndian.PutUint32(message[2:6], keysym)
	_ = b.writeAll(message[:])
}

func (b *darwinBackend) InjectPointer(mask byte, x, y int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	var message [10]byte
	message[0] = 'P'
	message[1] = mask
	binary.BigEndian.PutUint32(message[2:6], uint32(int32(x)))
	binary.BigEndian.PutUint32(message[6:10], uint32(int32(y)))
	_ = b.writeAll(message[:])
}

func (b *darwinBackend) ReadClipboard() (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return "", errors.New("macOS remote desktop backend is closed")
	}
	if err := b.writeAll([]byte{'R'}); err != nil {
		return "", fmt.Errorf("request macOS clipboard: %w", err)
	}
	if err := b.readStatus(); err != nil {
		return "", err
	}
	lengthData, err := b.readExact(4)
	if err != nil {
		return "", fmt.Errorf("read macOS clipboard length: %w", err)
	}
	length := binary.BigEndian.Uint32(lengthData)
	if length > 4*1024*1024 {
		return "", errors.New("macOS clipboard text is too large")
	}
	data, err := b.readExact(int(length))
	if err != nil {
		return "", fmt.Errorf("read macOS clipboard text: %w", err)
	}
	return string(data), nil
}

func (b *darwinBackend) WriteClipboard(text string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return errors.New("macOS remote desktop backend is closed")
	}
	if len(text) > 4*1024*1024 {
		return errors.New("macOS clipboard text is too large")
	}
	var header bytes.Buffer
	header.WriteByte('W')
	_ = binary.Write(&header, binary.BigEndian, uint32(len(text)))
	header.WriteString(text)
	if err := b.writeAll(header.Bytes()); err != nil {
		return fmt.Errorf("write macOS clipboard request: %w", err)
	}
	return b.readStatus()
}

func (b *darwinBackend) IsSecureDesktop() bool { return false }

func (b *darwinBackend) Close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	_, _ = b.stdin.Write([]byte{'Q'})
	_ = b.stdin.Close()
	cmd := b.cmd
	b.mu.Unlock()
	if cmd == nil {
		return
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = cmd.Process.Kill()
		<-done
	}
}
