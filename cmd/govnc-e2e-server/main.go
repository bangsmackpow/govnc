// Command govnc-e2e-server is a local end-to-end test stand-in for the
// real GoVNC server. It uses the same rfb.Serve browser transport, relay
// client, session config and browser/wire protocol, but feeds a synthetic
// framebuffer so browser-viewer tests can run on headless or locked desktops.
// It is not part of released GoVNC builds; see README.md for usage.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/bangsmackpow/govnc/internal/relayws"
	"github.com/bangsmackpow/govnc/internal/rfb"
	"github.com/bangsmackpow/govnc/internal/session"
)

const (
	frameWidth  = 1280
	frameHeight = 720
	capsJSON    = "{\"capabilities\":[\"browser-v1\"]}\n"
)

type fakeServer struct {
	mu           sync.Mutex
	events       *os.File
	pointerX     int
	pointerY     int
	mask         byte
	keysDown     map[uint32]bool
	clipboardOut string
	frame        *image.RGBA
	dirty        bool
}

func (s *fakeServer) logEvent(payload map[string]any) {
	if s.events == nil {
		return
	}
	payload["at"] = time.Now().UTC().Format(time.RFC3339Nano)
	encoded, err := json.Marshal(payload)
	if err != nil {
		return
	}
	s.mu.Lock()
	_, _ = s.events.Write(append(encoded, '\n'))
	s.mu.Unlock()
}

func (s *fakeServer) buildFrameLocked() *image.RGBA {
	if s.frame != nil && !s.dirty {
		return s.frame
	}
	img := image.NewRGBA(image.Rect(0, 0, frameWidth, frameHeight))
	for y := 0; y < frameHeight; y++ {
		for x := 0; x < frameWidth; x++ {
			r := uint8((x * 255) / frameWidth)
			g := uint8((y * 255) / frameHeight)
			b := uint8(40 + ((x/80+y/80)%2)*80)
			offset := img.PixOffset(x, y)
			img.Pix[offset] = r
			img.Pix[offset+1] = g
			img.Pix[offset+2] = b
			img.Pix[offset+3] = 255
		}
	}
	// Color bars along the top.
	bars := []color.RGBA{
		{230, 60, 60, 255}, {240, 160, 50, 255}, {240, 220, 70, 255}, {90, 200, 90, 255},
		{70, 170, 230, 255}, {90, 100, 230, 255}, {170, 90, 220, 255},
	}
	barWidth := frameWidth / len(bars)
	for i, bar := range bars {
		for y := 12; y < 92; y++ {
			for x := i * barWidth; x < (i+1)*barWidth; x++ {
				img.SetRGBA(x, y, bar)
			}
		}
	}
	// Pointer marker: moves with remote pointer callbacks.
	if s.pointerX > 0 || s.pointerY > 0 {
		marker := color.RGBA{255, 255, 255, 255}
		if s.mask != 0 {
			marker = color.RGBA{0, 220, 120, 255}
		}
		for y := s.pointerY - 8; y <= s.pointerY+8; y++ {
			for x := s.pointerX - 8; x <= s.pointerX+8; x++ {
				if x >= 0 && x < frameWidth && y >= 0 && y < frameHeight {
					img.SetRGBA(x, y, marker)
				}
			}
		}
	}
	s.frame = img
	s.dirty = false
	return img
}

func (s *fakeServer) capture() (*image.RGBA, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buildFrameLocked(), nil
}

func (s *fakeServer) cursor() *rfb.CursorImage {
	const w, h = 16, 16
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x <= y && x < 9 {
				img.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
			}
		}
	}
	return &rfb.CursorImage{Width: w, Height: h, HotspotX: 0, HotspotY: 0, Image: img}
}

func (s *fakeServer) onPointer(mask byte, x, y int) {
	s.mu.Lock()
	s.mask = mask
	s.pointerX = x
	s.pointerY = y
	s.dirty = true
	s.mu.Unlock()
	s.logEvent(map[string]any{"type": "pointer", "mask": mask, "x": x, "y": y})
}

func (s *fakeServer) onKey(keysym uint32, down bool) {
	s.mu.Lock()
	if s.keysDown == nil {
		s.keysDown = map[uint32]bool{}
	}
	if down {
		s.keysDown[keysym] = true
	} else {
		delete(s.keysDown, keysym)
	}
	s.dirty = true
	s.mu.Unlock()
	s.logEvent(map[string]any{"type": "key", "keysym": keysym, "down": down})
}

func (s *fakeServer) onClipboard(text string) {
	s.mu.Lock()
	s.clipboardOut = text
	s.mu.Unlock()
	s.logEvent(map[string]any{"type": "clipboard-from-browser", "text": text})
}

func writeSessionFile(path, content string) error {
	if path == "" {
		return nil
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	temp := path + ".tmp"
	if err := os.WriteFile(temp, []byte(content), 0o600); err != nil {
		return err
	}
	_ = os.Remove(path)
	return os.Rename(temp, path)
}

func main() {
	cfg, err := session.ConfigFromEnv(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fatal:", err)
		os.Exit(1)
	}
	if len(cfg.BrowserKey) != 32 {
		fmt.Fprintln(os.Stderr, "fatal: fake GoVNC server requires GOVNC_BROWSER_KEY")
		os.Exit(1)
	}
	if cfg.FingerprintFile == "" || cfg.CapabilitiesFile == "" {
		fmt.Fprintln(os.Stderr, "fatal: fake GoVNC server requires fingerprint and capabilities files")
		os.Exit(1)
	}
	eventsPath := strings.TrimSpace(os.Getenv("RMM_E2E_FAKE_GOVNC_EVENTS"))
	if eventsPath == "" {
		fmt.Fprintln(os.Stderr, "fatal: RMM_E2E_FAKE_GOVNC_EVENTS is required")
		os.Exit(1)
	}
	controlPath := strings.TrimSpace(os.Getenv("RMM_E2E_FAKE_GOVNC_CONTROL"))
	if eventsPath != "" {
		_ = os.MkdirAll(filepath.Dir(eventsPath), 0o700)
	}
	events, err := os.OpenFile(eventsPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fatal: open events file:", err)
		os.Exit(1)
	}
	defer events.Close()

	cert, fingerprint, err := rfb.GenerateEphemeralCertificate()
	if err != nil {
		fmt.Fprintln(os.Stderr, "fatal: TLS certificate:", err)
		os.Exit(1)
	}
	if err := writeSessionFile(cfg.CapabilitiesFile, capsJSON); err != nil {
		fmt.Fprintln(os.Stderr, "fatal: capabilities file:", err)
		os.Exit(1)
	}
	if err := writeSessionFile(cfg.FingerprintFile, fingerprint); err != nil {
		fmt.Fprintln(os.Stderr, "fatal: fingerprint file:", err)
		os.Exit(1)
	}

	rawStream, err := relayws.Dial(cfg.Relay.URL, cfg.Relay.Ticket, 15*time.Second)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fatal: relay dial:", err)
		os.Exit(1)
	}
	defer rawStream.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
		<-signals
		cancel()
	}()

	fake := &fakeServer{events: events, keysDown: map[uint32]bool{}, dirty: true}
	fake.logEvent(map[string]any{"type": "started", "sessionId": cfg.SessionID, "pid": os.Getpid()})

	clipboardCh := make(chan string, 8)
	if controlPath != "" {
		go func() {
			last := ""
			ticker := time.NewTicker(100 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					data, readErr := os.ReadFile(controlPath)
					if readErr != nil {
						continue
					}
					text := string(data)
					if text == "" || text == last {
						continue
					}
					last = text
					fake.logEvent(map[string]any{"type": "clipboard-to-browser", "text": text})
					select {
					case clipboardCh <- text:
					default:
					}
				}
			}
		}()
	}

	opts := rfb.ServerOptions{
		DesktopName:     "Synthetic E2E Desktop (" + strconv.Itoa(frameWidth) + "x" + strconv.Itoa(frameHeight) + ")",
		MaxSeconds:      cfg.MaxSeconds,
		Certificate:     cert,
		Capture:         fake.capture,
		Cursor:          fake.cursor,
		ServerClipboard: clipboardCh,
		OnClipboard:     fake.onClipboard,
		OnKey:           fake.onKey,
		OnPointer:       fake.onPointer,
		BrowserKey:      cfg.BrowserKey,
	}
	// Keep the certificate in sync with the fingerprint written above.
	fake.logEvent(map[string]any{"type": "serving", "fingerprint": fingerprint})
	if err := rfb.Serve(ctx, rawStream, opts); err != nil {
		fake.logEvent(map[string]any{"type": "error", "error": err.Error()})
		fmt.Fprintln(os.Stderr, "fatal:", err)
		os.Exit(1)
	}
	fake.logEvent(map[string]any{"type": "ended"})
}
