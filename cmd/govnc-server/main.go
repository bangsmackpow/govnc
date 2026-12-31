// Command govnc-server is the on-demand headless GoVNC server launched by the
// OpenRMM agent. It connects outbound to the remote-session relay, never opens
// a listening socket, and exits when the viewer disconnects or maxSeconds elapses.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/bangsmackpow/govnc/internal/browserwire"
	"github.com/bangsmackpow/govnc/internal/buildinfo"
	"github.com/bangsmackpow/govnc/internal/platform"
	"github.com/bangsmackpow/govnc/internal/relayws"
	"github.com/bangsmackpow/govnc/internal/rfb"
	"github.com/bangsmackpow/govnc/internal/session"
)

const (
	// browserProbeTimeout bounds how long a browser-enabled server waits for a
	// viewer's first byte before assuming a native RFB client (which waits for
	// the server banner) and starting the native handshake.
	browserProbeTimeout = 600 * time.Millisecond
	// browserCapabilitiesJSON is written to GOVNC_CAPABILITIES_FILE so the
	// OpenRMM agent can advertise supported viewer features to the portal.
	browserCapabilitiesJSON = "{\"capabilities\":[\"browser-v1\"]}\n"
)

type sessionLog struct {
	mu   sync.Mutex
	file *os.File
}

func newSessionLog(path string) *sessionLog {
	if path == "" {
		path = filepath.Join(os.TempDir(), "OpenRMM-goVNC.log")
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return &sessionLog{}
	}
	return &sessionLog{file: file}
}

func (l *sessionLog) write(message string) {
	if l == nil {
		return
	}
	line := fmt.Sprintf("%s %s\n", time.Now().Format(time.RFC3339), message)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		_, _ = l.file.WriteString(line)
	}
	fmt.Fprint(os.Stderr, line)
}

func (l *sessionLog) fatal(err error) {
	l.write("fatal: " + err.Error())
	if l.file != nil {
		_ = l.file.Close()
	}
	os.Exit(1)
}

type countingStream struct {
	io.ReadWriteCloser
	bytesIn  atomic.Int64
	bytesOut atomic.Int64
}

func (s *countingStream) Read(p []byte) (int, error) {
	n, err := s.ReadWriteCloser.Read(p)
	s.bytesIn.Add(int64(n))
	return n, err
}

func (s *countingStream) Write(p []byte) (int, error) {
	n, err := s.ReadWriteCloser.Write(p)
	s.bytesOut.Add(int64(n))
	return n, err
}

func writeFingerprintFile(path, fingerprint string) error {
	return writeSessionFile(path, fingerprint)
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
	var sessionEnvPath string
	for index := 1; index < len(os.Args); index++ {
		arg := os.Args[index]
		switch {
		case arg == "--version" || arg == "-version":
			fmt.Printf("GoVNC Server %s\n", buildinfo.Version)
			return
		case arg == "--help" || arg == "-h" || arg == "/?":
			fmt.Println("Usage: govnc-server [--version|--help] [--session-env <file>]")
			fmt.Println("Session configuration is supplied by GOVNC_RELAY_URL, GOVNC_RELAY_AUTH,")
			fmt.Println("GOVNC_SESSION_ID, GOVNC_MAX_SECONDS, GOVNC_LOG, GOVNC_TLS_FINGERPRINT_FILE,")
			fmt.Println("GOVNC_PID_FILE, GOVNC_BROWSER_KEY, GOVNC_CAPABILITIES_FILE, and (Windows)")
			fmt.Println("GOVNC_SAS_EVENT, or loaded with --session-env for the macOS application-bundle")
			fmt.Println("launch path. When GOVNC_BROWSER_KEY is set, the server also accepts encrypted")
			fmt.Println("browser-viewer connections on the same relay stream.")
			return
		case arg == "--session-env":
			if index+1 >= len(os.Args) || strings.TrimSpace(os.Args[index+1]) == "" {
				fmt.Fprintln(os.Stderr, "fatal: --session-env requires a file path")
				os.Exit(1)
			}
			sessionEnvPath = os.Args[index+1]
			index++
		case strings.HasPrefix(arg, "--session-env="):
			sessionEnvPath = strings.TrimPrefix(arg, "--session-env=")
		}
	}
	if sessionEnvPath != "" {
		if err := session.LoadEnvFile(sessionEnvPath); err != nil {
			fmt.Fprintf(os.Stderr, "fatal: load session env: %v\n", err)
			os.Exit(1)
		}
	}

	cfg, err := session.ConfigFromEnv(os.Getenv)
	log := newSessionLog(cfg.LogPath)
	if err != nil {
		log.fatal(err)
	}
	defer func() {
		if log.file != nil {
			_ = log.file.Close()
		}
	}()

	log.write(fmt.Sprintf("GoVNC server %s starting (pid=%d): %s", buildinfo.Version, os.Getpid(), cfg))
	if cfg.PIDFile != "" {
		if err := writeFingerprintFile(cfg.PIDFile, fmt.Sprintf("%d\n", os.Getpid())); err != nil {
			log.fatal(fmt.Errorf("write PID file: %w", err))
		}
		defer os.Remove(cfg.PIDFile)
	}
	hostname, _ := os.Hostname()
	backend, err := platform.Open()
	if err != nil {
		log.fatal(err)
	}
	defer backend.Close()
	// Capture preflight before connecting to the relay so unsupported desktops
	// fail with a concrete reason and an actionable agent status.
	if frame, err := backend.Capture(); err != nil || frame == nil {
		if err == nil {
			err = fmt.Errorf("capture preflight returned no frame")
		}
		log.fatal(fmt.Errorf("capture unavailable: %w", err))
	}
	cert, fingerprint, err := rfb.GenerateEphemeralCertificate()
	if err != nil {
		log.fatal(err)
	}
	if len(cfg.BrowserKey) > 0 && cfg.CapabilitiesFile != "" {
		if err := writeSessionFile(cfg.CapabilitiesFile, browserCapabilitiesJSON); err != nil {
			log.fatal(fmt.Errorf("write capabilities file: %w", err))
		}
	}
	log.write("tls-fingerprint=" + fingerprint)
	if err := writeFingerprintFile(cfg.FingerprintFile, fingerprint); err != nil {
		log.fatal(fmt.Errorf("write TLS fingerprint file: %w", err))
	}

	rawStream, err := relayws.Dial(cfg.Relay.URL, cfg.Relay.Ticket, 15*time.Second)
	if err != nil {
		log.fatal(err)
	}
	stream := &countingStream{ReadWriteCloser: rawStream}
	defer stream.Close()
	log.write("connected to relay")

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	ctx, cancelTimeout := context.WithTimeout(ctx, time.Duration(cfg.MaxSeconds)*time.Second)
	defer cancelTimeout()

	clipboardCh := make(chan string, 4)
	var clipboardMu sync.Mutex
	lastClipboard := ""
	go func() {
		ticker := time.NewTicker(300 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if backend.IsSecureDesktop() {
					clipboardMu.Lock()
					lastClipboard = ""
					clipboardMu.Unlock()
					continue
				}
				text, err := backend.ReadClipboard()
				if err != nil || text == "" {
					continue
				}
				clipboardMu.Lock()
				changed := text != lastClipboard
				if changed {
					lastClipboard = text
				}
				clipboardMu.Unlock()
				if changed {
					select {
					case clipboardCh <- text:
					default:
					}
				}
			}
		}
	}()

	opts := rfb.ServerOptions{
		DesktopName:     "OpenRMM Remote (" + hostname + ")",
		MaxSeconds:      cfg.MaxSeconds,
		Certificate:     cert,
		Capture:         backend.Capture,
		Cursor:          func() *rfb.CursorImage { return convertCursor(backend.Cursor()) },
		ServerClipboard: clipboardCh,
		OnKey:           backend.InjectKey,
		OnPointer:       backend.InjectPointer,
		OnClipboard: func(text string) {
			clipboardMu.Lock()
			lastClipboard = text
			clipboardMu.Unlock()
			_ = backend.WriteClipboard(text)
		},
	}

	// A single relay stream can carry either a native VeNCrypt/TLS RFB viewer
	// or the encrypted browser transport. Browser viewers send their preamble
	// immediately; native viewers wait for the server banner, so a short probe
	// distinguishes the two without altering the native wire protocol.
	pump := browserwire.NewPump(stream)
	browserMode := false
	if len(cfg.BrowserKey) > 0 {
		if first, ok := pump.PeekFirst(browserProbeTimeout); ok && first == browserwire.Preamble[0] {
			browserMode = true
		}
	}
	if browserMode {
		log.write("viewer transport: browser")
		err = rfb.ServeBrowser(ctx, pump, opts, cfg.BrowserKey)
	} else {
		log.write("viewer transport: native")
		err = rfb.Serve(ctx, pump, opts)
	}
	if err != nil {
		log.fatal(err)
	}
	log.write(fmt.Sprintf("session ended: bytesIn=%d bytesOut=%d", stream.bytesIn.Load(), stream.bytesOut.Load()))
}

func convertCursor(cursor *platform.CursorImage) *rfb.CursorImage {
	if cursor == nil {
		return nil
	}
	return &rfb.CursorImage{
		HotspotX: cursor.HotspotX,
		HotspotY: cursor.HotspotY,
		Width:    cursor.Width,
		Height:   cursor.Height,
		Image:    cursor.Image,
	}
}
