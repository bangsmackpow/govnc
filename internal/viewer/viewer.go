// Package viewer implements the cross-platform Gio GoVNC viewer window.
package viewer

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/bangsmackpow/govnc/internal/endpoint"
	"github.com/bangsmackpow/govnc/internal/rfb"
)

// Options are the viewer CLI options.
type Options struct {
	Host             string
	Port             int
	RelayURL         string
	Ticket           string
	TLSFingerprint   string
	Username         string
	Password         string
	HasUsername      bool
	HasPassword      bool
	Shared           bool
	NoReconnect      bool
	NoPasswordPrompt bool
	ViewOnly         bool
	ClipboardMode    string
	FullScreen       bool
	AutoConnect      bool
}

type connectSettings struct {
	Host           string
	Port           int
	RelayURL       string
	Ticket         string
	TLSFingerprint string
	Username       string
	Password       string
	HasUsername    bool
	HasPassword    bool
	Shared         bool
}

type viewer struct {
	w     *app.Window
	theme *material.Theme
	opts  Options

	hostEditor     widget.Editor
	portEditor     widget.Editor
	userEditor     widget.Editor
	passwordEditor widget.Editor
	connectBtn     widget.Clickable
	disconnectBtn  widget.Clickable
	fitBtn         widget.Clickable
	fullScreenBtn  widget.Clickable
	toolsBtn       widget.Clickable
	topBarHover    widget.Clickable

	toolsMenuOpen    bool
	sendKeysMenuOpen bool
	menuDismissBtn   widget.Clickable
	menuBgBtn        widget.Clickable
	submenuBgBtn     widget.Clickable
	menuItems        [9]widget.Clickable
	keysMenuItems    [6]widget.Clickable
	toolsBtnPos      image.Point
	toolsBtnSize     image.Point

	aboutOpen  bool
	aboutOKBtn widget.Clickable
	aboutBgBtn widget.Clickable

	hostSubmitted     bool
	portSubmitted     bool
	passwordSubmitted bool

	promptUserEditor     widget.Editor
	promptPasswordEditor widget.Editor
	promptOKBtn          widget.Clickable
	promptCancelBtn      widget.Clickable
	promptTrustBtn       widget.Clickable
	promptBackdropBtn    widget.Clickable
	promptReq            *promptRequest
	promptJustOpened     bool
	promptEditorSubmit   bool
	promptCh             chan promptRequest

	done     chan struct{}
	doneOnce sync.Once

	mu                sync.Mutex
	client            *rfb.Client
	frame             *image.RGBA
	frameVersion      uint64
	connecting        bool
	connected         bool
	statusText        string
	errorText         string
	fitMode           bool
	viewOnly          bool
	clipboardMode     string
	fullScreen        bool
	autoReconnect     bool
	autoHideToolbar   bool
	toolbarShownUntil time.Time
	pressedKeys       map[uint32]bool
	lastFullscreenKey time.Time
	prefsPath         string
	telemetry         telemetryTracker
	telemetryText     string
	noticeText        string
	noticeSeq         uint64
	imageRect         image.Rectangle
	scale             float32
	imageOffset       f32.Point
	pointerMask       byte
	pointerPos        f32.Point
	pointerInside     bool
	cursor            *rfb.CursorImage
	pendingClipboard  string
	hasPendingClip    bool
	clipboardSeen     bool
	lastSentClipboard string
	lastLocalApplied  string
	canvasTag         struct{}
	clipboardTag      struct{}
	sendClipActive    bool

	gen      uint64
	session  *connectSettings
	abort    chan struct{}
	cancel   context.CancelFunc
	lastPoll time.Time
}

// Run starts the Gio event loop. It does not return until the window closes.
func Run(opts Options) error {
	prefsPath := preferencesPath()
	prefs := loadPreferences(prefsPath)
	clipboardMode := prefs.ClipboardMode
	if opts.ClipboardMode != "" && opts.ClipboardMode != "both" {
		clipboardMode = opts.ClipboardMode
	}
	startFullScreen := opts.FullScreen || prefs.FullScreen
	v := &viewer{
		opts:            opts,
		fitMode:         prefs.FitMode,
		viewOnly:        opts.ViewOnly || prefs.ViewOnly,
		clipboardMode:   clipboardMode,
		fullScreen:      startFullScreen,
		autoReconnect:   !opts.NoReconnect && strings.TrimSpace(opts.RelayURL) == "",
		autoHideToolbar: prefs.AutoHideToolbar,
		prefsPath:       prefsPath,
		statusText:      "Not connected",
		promptCh:        make(chan promptRequest, 4),
		done:            make(chan struct{}),
		pressedKeys:     map[uint32]bool{},
	}
	if v.clipboardMode == "" {
		v.clipboardMode = "both"
	}
	v.theme = newViewerTheme()
	v.hostEditor.SingleLine = true
	v.portEditor.SingleLine = true
	v.userEditor.SingleLine = true
	v.passwordEditor.SingleLine = true
	v.portEditor.Alignment = text.Middle
	v.passwordEditor.Mask = '•'
	v.hostEditor.SetText(opts.Host)
	if opts.Port != 0 {
		v.portEditor.SetText(fmt.Sprintf("%d", opts.Port))
	}
	v.userEditor.SetText(opts.Username)
	if opts.HasPassword {
		v.passwordEditor.SetText(opts.Password)
	}

	// Periodic invalidation keeps clipboard polling and status fresh even when
	// the remote desktop is idle.
	go func() {
		ticker := time.NewTicker(350 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				v.invalidate()
			case <-v.done:
				return
			}
		}
	}()

	go func() {
		window := new(app.Window)
		v.w = window
		winOpts := []app.Option{app.Title("GoVNC"), app.Size(unit.Dp(1180), unit.Dp(760))}
		if startFullScreen {
			winOpts = append(winOpts, app.Fullscreen.Option())
		}
		window.Option(winOpts...)
		if opts.AutoConnect {
			go v.autoConnect()
		}
		if err := v.loop(); err != nil {
			window.Perform(system.ActionClose)
		}
	}()
	app.Main()
	return nil
}

func (v *viewer) loop() error {
	var ops op.Ops
	for {
		switch e := v.w.Event().(type) {
		case app.DestroyEvent:
			v.doneOnce.Do(func() { close(v.done) })
			v.disconnect()
			return e.Err
		case app.ConfigEvent:
			next := e.Config.Mode == app.Fullscreen
			v.mu.Lock()
			changed := v.fullScreen != next
			v.fullScreen = next
			v.mu.Unlock()
			if changed {
				v.persistPreferences()
			}
		case app.FrameEvent:
			v.drainPrompts()
			gtx := app.NewContext(&ops, e)
			v.layout(gtx)
			e.Frame(gtx.Ops)
		}
	}
}

func (v *viewer) invalidate() {
	if v.w != nil {
		v.w.Invalidate()
	}
}

func (v *viewer) setStatus(status string) {
	v.mu.Lock()
	v.statusText = status
	v.mu.Unlock()
	v.invalidate()
}

func (v *viewer) setError(err error) {
	v.mu.Lock()
	if err != nil {
		v.errorText = err.Error()
	} else {
		v.errorText = ""
	}
	v.mu.Unlock()
	v.invalidate()
}

func (v *viewer) setNotice(text string) {
	v.mu.Lock()
	v.noticeText = text
	v.noticeSeq++
	seq := v.noticeSeq
	v.mu.Unlock()
	v.invalidate()
	go func() {
		timer := time.NewTimer(4 * time.Second)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-v.done:
			return
		}
		v.mu.Lock()
		if v.noticeSeq == seq {
			v.noticeText = ""
		}
		v.mu.Unlock()
		v.invalidate()
	}()
}

func (v *viewer) persistPreferences() {
	v.mu.Lock()
	prefs := preferences{
		FitMode:         v.fitMode,
		ViewOnly:        v.viewOnly,
		ClipboardMode:   v.clipboardMode,
		FullScreen:      v.fullScreen,
		AutoHideToolbar: v.autoHideToolbar,
	}
	path := v.prefsPath
	v.mu.Unlock()
	if strings.TrimSpace(path) != "" {
		_ = savePreferences(path, prefs)
	}
}

func (v *viewer) autoConnect() {
	settings := &connectSettings{
		Host:           v.opts.Host,
		Port:           v.opts.Port,
		RelayURL:       v.opts.RelayURL,
		Ticket:         v.opts.Ticket,
		TLSFingerprint: v.opts.TLSFingerprint,
		Username:       v.opts.Username,
		Password:       v.opts.Password,
		HasUsername:    v.opts.HasUsername,
		HasPassword:    v.opts.HasPassword,
		Shared:         v.opts.Shared,
	}
	if settings.RelayURL == "" {
		port := settings.Port
		if port == 0 {
			port = 5900
		}
		host, parsedPort, err := endpoint.Parse(settings.Host, port)
		if err != nil {
			v.setError(err)
			v.setStatus("Disconnected")
			return
		}
		settings.Host, settings.Port = host, parsedPort
	}
	if settings.Port == 0 {
		settings.Port = 5900
	}
	v.mu.Lock()
	v.gen++
	gen := v.gen
	v.session = settings
	v.mu.Unlock()
	go v.beginAttempt(settings, gen, 0)
}

// startConnectFromControls snapshots the editor fields on the UI goroutine and
// starts a fresh connection attempt.
func (v *viewer) startConnectFromControls() {
	v.mu.Lock()
	busy := v.connecting || v.connected
	v.mu.Unlock()
	if busy {
		return
	}
	opts := v.opts
	settings := &connectSettings{
		RelayURL:       opts.RelayURL,
		Ticket:         opts.Ticket,
		TLSFingerprint: opts.TLSFingerprint,
		Username:       v.userEditor.Text(),
		Password:       v.passwordEditor.Text(),
		HasUsername:    v.userEditor.Text() != "",
		HasPassword:    v.passwordEditor.Text() != "",
		Shared:         opts.Shared,
	}
	if settings.RelayURL == "" {
		inPort := strings.TrimSpace(v.portEditor.Text())
		port := 5900
		if inPort != "" {
			var parsed int
			if _, err := fmt.Sscanf(inPort, "%d", &parsed); err != nil || parsed < 1 || parsed > 65535 {
				v.setStatus("Disconnected")
				v.setError(errors.New("port must be a number between 1 and 65535"))
				return
			}
			port = parsed
		}
		host, parsedPort, err := endpoint.Parse(strings.TrimSpace(v.hostEditor.Text()), port)
		if err != nil {
			v.setStatus("Disconnected")
			v.setError(err)
			return
		}
		settings.Host, settings.Port = host, parsedPort
	}
	v.mu.Lock()
	v.gen++
	gen := v.gen
	v.cancelAttemptLocked()
	v.session = settings
	v.mu.Unlock()
	go v.beginAttempt(settings, gen, 0)
}

func (v *viewer) cancelAttemptLocked() {
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
	if v.abort != nil {
		close(v.abort)
		v.abort = nil
	}
}

func (v *viewer) updateSession(gen uint64, fn func(*connectSettings)) {
	v.mu.Lock()
	if gen == v.gen && v.session != nil {
		fn(v.session)
	}
	v.mu.Unlock()
}

func formatConnectEndpoint(settings *connectSettings) string {
	if settings == nil {
		return ""
	}
	if strings.TrimSpace(settings.RelayURL) != "" {
		return "OpenRMM remote session"
	}
	host := settings.Host
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	return fmt.Sprintf("%s:%d", host, settings.Port)
}

func sanitizeDesktopName(name string) string {
	var builder strings.Builder
	for _, r := range name {
		if r < 0x20 || r == 0x7F {
			builder.WriteByte(' ')
			continue
		}
		builder.WriteRune(r)
	}
	return strings.TrimSpace(builder.String())
}

func (v *viewer) beginAttempt(settings *connectSettings, gen uint64, attempt int) {
	v.mu.Lock()
	if gen != v.gen || v.connected || v.connecting {
		v.mu.Unlock()
		return
	}
	v.connecting = true
	v.errorText = ""
	endpoint := formatConnectEndpoint(settings)
	if attempt > 0 {
		v.statusText = fmt.Sprintf("Reconnecting (attempt %d) to %s…", attempt, endpoint)
	} else {
		v.statusText = fmt.Sprintf("Connecting to %s…", endpoint)
	}
	v.cancelAttemptLocked()
	abort := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	v.abort = abort
	v.cancel = cancel
	v.frame = nil
	v.frameVersion++
	v.cursor = nil
	v.pointerInside = false
	v.pointerMask = 0
	v.pendingClipboard = ""
	v.hasPendingClip = false
	v.clipboardSeen = false
	v.lastSentClipboard = ""
	v.lastLocalApplied = ""
	v.telemetry = telemetryTracker{}
	v.telemetryText = ""
	v.toolbarShownUntil = time.Time{}
	v.pressedKeys = map[uint32]bool{}
	v.mu.Unlock()
	v.invalidate()

	rfbOpts := rfb.Options{
		Host:               settings.Host,
		Port:               settings.Port,
		RelayURL:           settings.RelayURL,
		Ticket:             settings.Ticket,
		TrustedFingerprint: settings.TLSFingerprint,
		Username:           settings.Username,
		Password:           settings.Password,
		HasUsername:        settings.HasUsername,
		HasPassword:        settings.HasPassword,
		Shared:             settings.Shared,
		ConnectTimeout:     10 * time.Second,
		HandshakeTimeout:   15 * time.Second,
	}
	if !v.opts.NoPasswordPrompt {
		rfbOpts.PasswordPrompt = func() (string, error) {
			resp, err := v.askPrompt(promptPassword, rfb.CertificateInfo{}, abort)
			if err != nil {
				return "", err
			}
			if resp.canceled {
				return "", errPromptCanceled
			}
			v.updateSession(gen, func(s *connectSettings) {
				s.Password = resp.password
				s.HasPassword = true
			})
			return resp.password, nil
		}
		rfbOpts.CredentialsPrompt = func() (string, string, error) {
			resp, err := v.askPrompt(promptCredentials, rfb.CertificateInfo{}, abort)
			if err != nil {
				return "", "", err
			}
			if resp.canceled {
				return "", "", errPromptCanceled
			}
			v.updateSession(gen, func(s *connectSettings) {
				s.Username = resp.username
				s.Password = resp.password
				s.HasUsername = true
				s.HasPassword = true
			})
			return resp.username, resp.password, nil
		}
		rfbOpts.CertificatePrompt = func(info rfb.CertificateInfo) bool {
			resp, err := v.askPrompt(promptCertificate, info, abort)
			if err != nil || !resp.accepted {
				return false
			}
			v.updateSession(gen, func(s *connectSettings) {
				s.TLSFingerprint = strings.ToLower(info.FingerprintSHA256)
			})
			return true
		}
	}

	client, err := rfb.Dial(ctx, rfbOpts)
	v.mu.Lock()
	if gen != v.gen {
		v.mu.Unlock()
		cancel()
		if client != nil {
			_ = client.Close()
		}
		return
	}
	v.cancel = nil
	v.abort = nil
	if err != nil {
		v.connecting = false
		v.errorText = err.Error()
		v.statusText = "Disconnected"
		v.mu.Unlock()
		cancel()
		v.invalidate()
		if isRetryableConnectError(err) {
			v.scheduleReconnect(settings, gen, attempt+1)
		}
		return
	}
	cancel()
	v.client = client
	v.connected = true
	v.connecting = false
	v.errorText = ""
	status := "Connected to " + endpoint
	if name := sanitizeDesktopName(client.DesktopName()); name != "" {
		status += " — " + name
	}
	v.statusText = status
	v.mu.Unlock()
	v.invalidate()
	go v.readLoop(client, settings, gen)
}

func (v *viewer) readLoop(client *rfb.Client, settings *connectSettings, gen uint64) {
	for {
		message, err := client.ReadServerMessage()
		if err != nil {
			v.onDisconnected(client, settings, gen, err)
			return
		}
		switch message.Type {
		case "update", "cursor":
			v.mu.Lock()
			if message.Cursor != nil {
				v.cursor = message.Cursor
			}
			if frame := client.Framebuffer(); frame != nil {
				v.frame = frame
				v.frameVersion++
			}
			v.mu.Unlock()
			v.invalidate()
		case "clipboard":
			v.handleRemoteClipboard(message.Clipboard)
		case "bell":
			// No audible bell in the Go viewer yet.
		}
	}
}

func (v *viewer) handleRemoteClipboard(text string) {
	normalized := normalizeClipboard(text)
	if len(normalized) > maxViewerClipboard {
		return
	}
	v.mu.Lock()
	allowed := clipboardAllowsReceive(v.clipboardMode)
	if allowed {
		v.lastLocalApplied = normalized
		v.pendingClipboard = normalized
		v.hasPendingClip = true
	}
	v.mu.Unlock()
	if allowed {
		v.invalidate()
	}
}

func (v *viewer) onDisconnected(client *rfb.Client, settings *connectSettings, gen uint64, err error) {
	v.mu.Lock()
	if v.client != client || gen != v.gen {
		v.mu.Unlock()
		return
	}
	v.client = nil
	v.connected = false
	v.frame = nil
	v.cursor = nil
	v.frameVersion++
	v.pendingClipboard = ""
	v.hasPendingClip = false
	v.pointerMask = 0
	v.pressedKeys = map[uint32]bool{}
	v.telemetry = telemetryTracker{}
	v.telemetryText = ""
	v.statusText = "Disconnected"
	if err != nil && !errors.Is(err, io.EOF) {
		v.errorText = err.Error()
	} else {
		v.errorText = ""
	}
	v.mu.Unlock()
	v.invalidate()
	if isRetryableDisconnect(err) {
		v.scheduleReconnect(settings, gen, 1)
	}
}

func (v *viewer) scheduleReconnect(settings *connectSettings, gen uint64, attempt int) {
	if v.opts.NoReconnect || strings.TrimSpace(settings.RelayURL) != "" {
		return
	}
	delay := reconnectDelay(attempt)
	v.mu.Lock()
	if gen != v.gen || !v.autoReconnect {
		v.mu.Unlock()
		return
	}
	v.statusText = fmt.Sprintf("Reconnecting in %ds (attempt %d)…", int(delay.Seconds()), attempt)
	v.mu.Unlock()
	v.invalidate()
	go func() {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-v.done:
			return
		}
		v.mu.Lock()
		stale := gen != v.gen || !v.autoReconnect
		if stale {
			if gen == v.gen && strings.HasPrefix(v.statusText, "Reconnecting") {
				v.statusText = "Disconnected"
			}
		}
		v.mu.Unlock()
		if stale {
			v.invalidate()
			return
		}
		v.beginAttempt(settings, gen, attempt)
	}()
}

func (v *viewer) disconnect() {
	v.mu.Lock()
	v.gen++
	v.cancelAttemptLocked()
	client := v.client
	v.client = nil
	v.connected = false
	v.connecting = false
	v.frame = nil
	v.cursor = nil
	v.frameVersion++
	v.pendingClipboard = ""
	v.hasPendingClip = false
	v.pointerMask = 0
	v.pressedKeys = map[uint32]bool{}
	v.telemetry = telemetryTracker{}
	v.telemetryText = ""
	v.statusText = "Not connected"
	v.errorText = ""
	v.mu.Unlock()
	if client != nil {
		_ = client.Close()
	}
	v.invalidate()
}

func (v *viewer) setFullscreen(on bool) {
	v.mu.Lock()
	changed := v.fullScreen != on
	v.fullScreen = on
	v.mu.Unlock()
	if v.w != nil {
		if on {
			v.w.Option(app.Fullscreen.Option())
		} else {
			v.w.Option(app.Windowed.Option())
		}
	}
	if changed {
		v.persistPreferences()
	}
	v.invalidate()
}

func (v *viewer) toggleFullscreen() {
	v.mu.Lock()
	next := !v.fullScreen
	v.mu.Unlock()
	v.setFullscreen(next)
}

func (v *viewer) toggleAutoHideToolbar() {
	v.mu.Lock()
	v.autoHideToolbar = !v.autoHideToolbar
	v.toolbarShownUntil = time.Now().Add(4 * time.Second)
	v.mu.Unlock()
	v.persistPreferences()
	v.invalidate()
}

func (v *viewer) toggleViewOnly() {
	v.mu.Lock()
	v.viewOnly = !v.viewOnly
	enabled := v.viewOnly
	v.mu.Unlock()
	if enabled {
		v.releasePressedKeys()
		v.releasePointerState()
	}
	v.persistPreferences()
	v.invalidate()
}

func (v *viewer) toggleAutoReconnect() {
	v.mu.Lock()
	v.autoReconnect = !v.autoReconnect
	if v.autoReconnect {
		v.opts.NoReconnect = false
	}
	v.mu.Unlock()
	v.invalidate()
}

func (v *viewer) toggleClipboardSend() {
	v.mu.Lock()
	send := clipboardAllowsSend(v.clipboardMode)
	switch {
	case send && v.clipboardMode == "both":
		v.clipboardMode = "receive"
	case send && v.clipboardMode == "send":
		v.clipboardMode = "off"
	case !send && v.clipboardMode == "receive":
		v.clipboardMode = "both"
	default:
		v.clipboardMode = "send"
	}
	if !send {
		v.clipboardSeen = false
	}
	v.mu.Unlock()
	v.persistPreferences()
	v.invalidate()
}

func (v *viewer) toggleClipboardReceive() {
	v.mu.Lock()
	receive := clipboardAllowsReceive(v.clipboardMode)
	switch {
	case receive && v.clipboardMode == "both":
		v.clipboardMode = "send"
	case receive && v.clipboardMode == "receive":
		v.clipboardMode = "off"
	case !receive && v.clipboardMode == "send":
		v.clipboardMode = "both"
	default:
		v.clipboardMode = "receive"
	}
	v.mu.Unlock()
	v.persistPreferences()
	v.invalidate()
}

func (v *viewer) requestClipboardSend(gtx layout.Context) {
	v.mu.Lock()
	v.sendClipActive = true
	v.mu.Unlock()
	gtx.Execute(clipboard.ReadCmd{Tag: &v.clipboardTag})
}

func (v *viewer) sendShortcut(keysyms []uint32) {
	v.mu.Lock()
	viewOnly := v.viewOnly
	client := v.client
	v.mu.Unlock()
	if viewOnly || client == nil {
		return
	}
	if err := sendKeySequence(client.SendKeyEvent, keysyms); err != nil {
		v.setNotice("Send keys failed: " + err.Error())
	}
}

func (v *viewer) saveScreenshot() {
	v.mu.Lock()
	client := v.client
	var host string
	var port int
	if v.session != nil {
		host, port = v.session.Host, v.session.Port
	}
	v.mu.Unlock()
	if client == nil {
		return
	}
	frame := client.Framebuffer()
	if frame == nil {
		v.setNotice("No remote frame is available to save.")
		return
	}
	desktop := client.DesktopName()
	go func() {
		now := time.Now()
		path, err := writeScreenshotPNG(
			frame,
			defaultScreenshotDir(),
			screenshotFilename(host, port, desktop, now),
		)
		if err != nil {
			v.setNotice("Screenshot failed: " + err.Error())
			return
		}
		v.setNotice("Screenshot saved: " + filepath.Base(path))
	}()
}

func (v *viewer) layout(gtx layout.Context) {
	v.mu.Lock()
	connected := v.connected
	busy := v.connecting || connected
	reconnecting := !connected && !v.connecting && strings.HasPrefix(v.statusText, "Reconnecting")
	fitMode := v.fitMode
	v.mu.Unlock()

	// Process bar button clicks before laying out the controls so labels and
	// disabled states reflect the new state in the same frame.
	connectClicked := v.connectBtn.Clicked(gtx)
	disconnectClicked := v.disconnectBtn.Clicked(gtx)
	fitClicked := v.fitBtn.Clicked(gtx)
	fullScreenClicked := v.fullScreenBtn.Clicked(gtx)
	toolsClicked := v.toolsBtn.Clicked(gtx)

	if connectClicked && !busy {
		v.startConnectFromControls()
	}
	if disconnectClicked && (busy || reconnecting) {
		v.disconnect()
	}
	if fitClicked && connected {
		v.mu.Lock()
		v.fitMode = !v.fitMode
		v.mu.Unlock()
		v.persistPreferences()
		v.invalidate()
	}
	if fullScreenClicked {
		v.toggleFullscreen()
	}
	if toolsClicked {
		if v.toolsMenuOpen {
			v.toolsMenuOpen = false
			v.sendKeysMenuOpen = false
		} else if v.promptReq == nil && !v.aboutOpen {
			v.toolsMenuOpen = true
			v.sendKeysMenuOpen = false
		}
	}
	_ = fitMode

	if v.promptReq != nil || v.aboutOpen {
		v.toolsMenuOpen = false
		v.sendKeysMenuOpen = false
	}

	if e, ok := gtx.Event(transfer.TargetFilter{Target: &v.clipboardTag, Type: "application/text"}); ok {
		if data, ok := e.(transfer.DataEvent); ok {
			v.handleLocalClipboard(data)
		}
	}
	v.mu.Lock()
	hasPending := v.hasPendingClip
	pending := v.pendingClipboard
	v.hasPendingClip = false
	connected = v.connected
	clipMode := v.clipboardMode
	frame := v.frame
	frameVersion := v.frameVersion
	client := v.client
	v.mu.Unlock()
	if client != nil {
		stats := client.Stats()
		now := time.Now()
		v.mu.Lock()
		if v.telemetry.update(now, stats) {
			v.telemetryText = v.telemetry.String()
		}
		v.mu.Unlock()
	}
	v.mu.Lock()
	telemetryText := v.telemetryText
	notice := v.noticeText
	fullScreen := v.fullScreen
	autoHide := v.autoHideToolbar
	viewOnly := v.viewOnly
	pointerInside := v.pointerInside
	pointerY := v.pointerPos.Y
	shownUntil := v.toolbarShownUntil
	v.mu.Unlock()
	showChrome := toolbarChromeVisible(fullScreen && connected, autoHide, pointerInside, pointerY, time.Now(), shownUntil) ||
		v.toolsMenuOpen || v.aboutOpen
	if hasPending {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(pending))})
	}
	if connected && clipboardAllowsSend(clipMode) && time.Since(v.lastPoll) >= 500*time.Millisecond {
		v.lastPoll = time.Now()
		gtx.Execute(clipboard.ReadCmd{Tag: &v.clipboardTag})
	}

	if connected && v.promptReq == nil && !v.aboutOpen {
		// Keep keyboard focus on the remote desktop surface whenever a session
		// is active. The toolbar inputs are disabled while connected, and modal
		// dialogs take over focus while open.
		gtx.Execute(key.FocusCmd{Tag: &v.canvasTag})
	}

	paint.Fill(gtx.Ops, uiWindowBg)

	layout.Stack{}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !showChrome {
						return layout.Dimensions{}
					}
					return v.layoutControls(gtx, connected)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return v.layoutCanvas(gtx, frame, frameVersion, connected)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !showChrome {
						return layout.Dimensions{}
					}
					infoText := v.statusInfo(connected, viewOnly, frame, telemetryText)
					return v.layoutStatusBar(gtx, connected, viewOnly, infoText)
				}),
			)
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			if showChrome && fullScreen && connected && autoHide && v.topBarHover.Hovered() {
				v.mu.Lock()
				v.toolbarShownUntil = time.Now().Add(4 * time.Second)
				v.mu.Unlock()
			}
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			if strings.TrimSpace(notice) == "" {
				return layout.Dimensions{}
			}
			bottomInset := gtx.Dp(unit.Dp(18))
			if showChrome {
				bottomInset += gtx.Dp(unit.Dp(27))
			}
			v.layoutToast(gtx, notice, bottomInset)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			if v.promptReq == nil {
				return layout.Dimensions{}
			}
			v.layoutPrompt(gtx)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			if !v.aboutOpen {
				return layout.Dimensions{}
			}
			v.layoutAbout(gtx)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			if !v.toolsMenuOpen {
				return layout.Dimensions{}
			}
			v.layoutToolsMenu(gtx, connected, frame != nil && !frame.Bounds().Empty())
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
	)
}

func (v *viewer) layoutPrompt(gtx layout.Context) {
	req := v.promptReq
	if req == nil {
		return
	}
	select {
	case <-req.abort:
		v.promptReq = nil
		return
	default:
	}
	if v.promptOKBtn.Clicked(gtx) && req.kind != promptCertificate {
		v.submitPrompt(req)
		return
	}
	if v.promptTrustBtn.Clicked(gtx) && req.kind == promptCertificate {
		v.answerPrompt(promptResponse{accepted: true})
		return
	}
	if v.promptCancelBtn.Clicked(gtx) {
		v.answerPrompt(promptResponse{canceled: true})
		return
	}
	if v.promptBackdropBtn.Clicked(gtx) {
		// Swallow clicks on the dimmed backdrop; the prompt stays open.
	}
	if v.promptJustOpened {
		v.promptJustOpened = false
		if req.kind == promptCredentials {
			gtx.Execute(key.FocusCmd{Tag: &v.promptUserEditor})
		} else if req.kind == promptPassword {
			gtx.Execute(key.FocusCmd{Tag: &v.promptPasswordEditor})
		}
	}
	v.promptEditorSubmit = false

	layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = gtx.Constraints.Max
			return v.promptBackdropBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				defer clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops).Pop()
				paint.Fill(gtx.Ops, uiOverlay)
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(560)))
			macro := op.Record(gtx.Ops)
			dims := v.promptContent(gtx, req)
			call := macro.Stop()
			rect := image.Rectangle{Max: dims.Size}
			defer clip.UniformRRect(rect, gtx.Dp(unit.Dp(5))).Push(gtx.Ops).Pop()
			paint.FillShape(gtx.Ops, uiBorder, clip.UniformRRect(rect, gtx.Dp(unit.Dp(5))).Op(gtx.Ops))
			if rect.Dx() > 2 && rect.Dy() > 2 {
				paint.FillShape(gtx.Ops, uiDialogBg, clip.UniformRRect(rect.Inset(1), gtx.Dp(unit.Dp(4))).Op(gtx.Ops))
			}
			call.Add(gtx.Ops)
			return dims
		}),
	)
	if v.promptEditorSubmit && v.promptReq == req && req.kind != promptCertificate {
		v.promptEditorSubmit = false
		v.submitPrompt(req)
	}
}

func (v *viewer) submitPrompt(req *promptRequest) {
	switch req.kind {
	case promptPassword:
		v.answerPrompt(promptResponse{password: v.promptPasswordEditor.Text()})
	case promptCredentials:
		v.answerPrompt(promptResponse{
			username: v.promptUserEditor.Text(),
			password: v.promptPasswordEditor.Text(),
		})
	}
}

func (v *viewer) promptTitle(gtx layout.Context, text string) layout.Dimensions {
	label := material.Label(v.theme, unit.Sp(16), text)
	label.Color = uiBrand
	label.Font.Weight = font.Bold
	return layout.Inset{Bottom: unit.Dp(10)}.Layout(gtx, label.Layout)
}

func (v *viewer) promptDetail(gtx layout.Context, text string) layout.Dimensions {
	label := material.Label(v.theme, unit.Sp(12), text)
	label.Color = uiTextSoft
	return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, label.Layout)
}

func (v *viewer) promptEditorWidth(gtx layout.Context, e *widget.Editor, hint string, password bool) layout.Dimensions {
	width := min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(500)))
	gtx.Constraints.Min.X = width
	gtx.Constraints.Max.X = width
	return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return v.editorBox(gtx, e, hint, 500, password)
	})
}

func (v *viewer) promptButtons(gtx layout.Context, primary, accept, cancel string, primaryBtn, trustBtn *widget.Clickable) layout.Dimensions {
	target := primaryBtn
	if trustBtn != nil {
		target = trustBtn
	}
	base := uiButtonStyle{
		height: unit.Dp(30), textSize: unit.Sp(12.25), padH: unit.Dp(12),
		padV: unit.Dp(4), radius: unit.Dp(2),
	}
	accent := base
	accent.kind = uiButtonAccent
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return v.button(gtx, target, primary, accent)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return v.button(gtx, &v.promptCancelBtn, cancel, base)
			})
		}),
	)
}

func (v *viewer) promptContent(gtx layout.Context, req *promptRequest) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(16), Bottom: unit.Dp(16), Left: unit.Dp(18), Right: unit.Dp(18)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				switch req.kind {
				case promptPassword:
					return v.promptTitle(gtx, "VNC password required")
				case promptCredentials:
					return v.promptTitle(gtx, "VeNCrypt credentials required")
				default:
					return v.promptTitle(gtx, "Untrusted TLS certificate")
				}
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				switch req.kind {
				case promptPassword:
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return v.promptDetail(gtx, "Enter the VNC password for this remote desktop.")
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return v.promptEditorWidth(gtx, &v.promptPasswordEditor, "Password", true)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return v.promptButtons(gtx, "Connect", "Connect", "Cancel", &v.promptOKBtn, nil)
						}),
					)
				case promptCredentials:
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return v.promptDetail(gtx, "Enter the username and password for this remote desktop.")
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return v.promptEditorWidth(gtx, &v.promptUserEditor, "Username", false)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return v.promptEditorWidth(gtx, &v.promptPasswordEditor, "Password", true)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return v.promptButtons(gtx, "Connect", "Connect", "Cancel", &v.promptOKBtn, nil)
						}),
					)
				default:
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return v.promptDetail(gtx, "The server presented a certificate that is not trusted by this system. Verify the fingerprint before continuing.")
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return v.promptDetail(gtx, "Host: "+req.info.Host)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return v.promptDetail(gtx, "Subject: "+req.info.Subject)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return v.promptDetail(gtx, "Issuer: "+req.info.Issuer)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return v.promptDetail(gtx, "Valid: "+req.info.NotBefore+" to "+req.info.NotAfter+" (UTC)")
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return v.promptDetail(gtx, "SHA-256 fingerprint:")
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return v.promptDetail(gtx, formatFingerprintLines(req.info.FingerprintSHA256))
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return v.promptButtons(gtx, "Trust and connect", "Trust and connect", "Cancel", &v.promptOKBtn, &v.promptTrustBtn)
						}),
					)
				}
			}),
		)
	})
}

func formatFingerprintLines(fingerprint string) string {
	clean := strings.ToUpper(strings.ReplaceAll(fingerprint, ":", ""))
	var builder strings.Builder
	for i := 0; i < len(clean); i += 2 {
		if i > 0 {
			if i%32 == 0 {
				builder.WriteByte('\n')
			} else {
				builder.WriteByte(':')
			}
		}
		end := min(i+2, len(clean))
		builder.WriteString(clean[i:end])
	}
	return builder.String()
}

func (v *viewer) layoutCanvas(gtx layout.Context, frame *image.RGBA, frameVersion uint64, connected bool) layout.Dimensions {
	// Clip first so the canvas input area does not cover the toolbar or status
	// bar. event.Op must be emitted inside the active clip region.
	defer clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &v.canvasTag)

	for {
		e, ok := gtx.Event(
			pointer.Filter{Target: &v.canvasTag, Kinds: pointer.Press | pointer.Release | pointer.Move | pointer.Drag | pointer.Scroll | pointer.Enter | pointer.Leave | pointer.Cancel},
			key.FocusFilter{Target: &v.canvasTag},
			key.Filter{Focus: &v.canvasTag, Name: key.NameTab, Optional: allModifiers},
			key.Filter{Focus: &v.canvasTag, Optional: allModifiers},
		)
		if !ok {
			break
		}
		v.handleCanvasEvent(gtx, e)
	}

	// Paint background.
	paint.Fill(gtx.Ops, uiCanvasBg)
	if frame == nil || frame.Bounds().Empty() {
		v.mu.Lock()
		status := v.statusText
		errText := v.errorText
		connecting := v.connecting
		v.mu.Unlock()
		title := "GoVNC"
		subtitle := "Enter a host and port above, then click Connect."
		switch {
		case connected:
			title = "Connected"
			subtitle = "Waiting for the first frame…"
			if errText != "" {
				title = "Connection failed"
				subtitle = errText
			}
		case connecting:
			title = "Connecting…"
			subtitle = status
			if errText != "" {
				subtitle = errText
			}
		case errText != "":
			title = "Connection failed"
			subtitle = errText
		}
		width := min(max(0, gtx.Constraints.Max.X-gtx.Dp(unit.Dp(32))), gtx.Dp(unit.Dp(620)))
		full := gtx
		full.Constraints.Min = full.Constraints.Max
		return layout.Center.Layout(full, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = width
			gtx.Constraints.Max.X = width
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(v.theme, unit.Sp(26), title)
					lbl.Color = uiBrand
					lbl.Font.Weight = font.Bold
					lbl.Alignment = text.Middle
					return layout.Inset{Bottom: unit.Dp(10)}.Layout(gtx, lbl.Layout)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(v.theme, unit.Sp(13), subtitle)
					lbl.Color = uiTextSoft
					lbl.Alignment = text.Middle
					return lbl.Layout(gtx)
				}),
			)
		})
	}
	frameW, frameH := float32(frame.Bounds().Dx()), float32(frame.Bounds().Dy())
	if frameW <= 0 || frameH <= 0 {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}
	availW, availH := float32(gtx.Constraints.Max.X), float32(gtx.Constraints.Max.Y)
	v.mu.Lock()
	fit := v.fitMode
	v.mu.Unlock()
	scale := float32(1)
	if fit {
		scale = min(availW/frameW, availH/frameH)
	}
	if scale <= 0 {
		scale = 1
	}
	drawW, drawH := int(frameW*scale), int(frameH*scale)
	offX, offY := 0, 0
	if fit {
		offX = max(0, (int(availW)-drawW)/2)
		offY = max(0, (int(availH)-drawH)/2)
	}
	v.mu.Lock()
	v.imageRect = image.Rect(offX, offY, offX+drawW, offY+drawH)
	v.scale = scale
	v.imageOffset = f32.Pt(float32(offX), float32(offY))
	cursor := v.cursor
	pointerInside := v.pointerInside
	pointerPos := v.pointerPos
	imageRect := v.imageRect
	v.mu.Unlock()

	func() {
		defer op.Offset(image.Pt(offX, offY)).Push(gtx.Ops).Pop()
		defer clip.Rect(image.Rectangle{Max: image.Pt(drawW, drawH)}).Push(gtx.Ops).Pop()
		imgOp := paint.NewImageOp(frame)
		imgOp.Filter = paint.FilterLinear
		trans := f32.AffineId().Scale(f32.Point{}, f32.Pt(scale, scale))
		defer op.Affine(trans).Push(gtx.Ops).Pop()
		imgOp.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
	}()

	if cursor != nil && cursor.Image != nil && cursor.Width > 0 && cursor.Height > 0 && pointerInside &&
		pointerPos.X >= float32(imageRect.Min.X) && pointerPos.Y >= float32(imageRect.Min.Y) &&
		pointerPos.X < float32(imageRect.Max.X) && pointerPos.Y < float32(imageRect.Max.Y) {
		cx := int(pointerPos.X) - int(float32(cursor.HotspotX)*scale)
		cy := int(pointerPos.Y) - int(float32(cursor.HotspotY)*scale)
		defer op.Offset(image.Pt(cx, cy)).Push(gtx.Ops).Pop()
		cursorOp := paint.NewImageOp(cursor.Image)
		cursorOp.Filter = paint.FilterNearest
		trans := f32.AffineId().Scale(f32.Point{}, f32.Pt(scale, scale))
		defer op.Affine(trans).Push(gtx.Ops).Pop()
		cursorOp.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
	}
	_ = frameVersion
	_ = connected
	return layout.Dimensions{Size: gtx.Constraints.Max}
}

func (v *viewer) handleCanvasEvent(gtx layout.Context, e event.Event) {
	if v.promptReq != nil {
		return
	}
	if v.aboutOpen {
		if ke, ok := e.(key.Event); ok {
			v.handleKey(ke)
		}
		return
	}
	switch ev := e.(type) {
	case key.FocusEvent:
		if !ev.Focus {
			v.releasePressedKeys()
		}
	case pointer.Event:
		switch ev.Kind {
		case pointer.Cancel:
			v.releasePointerState()
			return
		case pointer.Leave:
			v.releasePointerState()
			return
		case pointer.Enter:
			v.recordPointer(ev.Position, true)
			return
		default:
			v.recordPointer(ev.Position, true)
		}
		if ev.Kind == pointer.Press {
			gtx.Execute(key.FocusCmd{Tag: &v.canvasTag})
		}
		if ev.Kind == pointer.Scroll {
			v.mu.Lock()
			current := v.pointerMask
			v.mu.Unlock()
			mask := current
			if ev.Scroll.Y > 0 {
				mask |= 8 // wheel up (RFB button 4)
			} else if ev.Scroll.Y < 0 {
				mask |= 16 // wheel down (RFB button 5)
			}
			v.sendPointer(mask, ev.Position)
			if mask != current {
				v.sendPointer(current, ev.Position)
			}
			return
		}
		mask := byte(0)
		if ev.Buttons.Contain(pointer.ButtonPrimary) {
			mask |= 1
		}
		if ev.Buttons.Contain(pointer.ButtonSecondary) {
			mask |= 4
		}
		if ev.Buttons.Contain(pointer.ButtonTertiary) {
			mask |= 2
		}
		v.mu.Lock()
		v.pointerMask = mask
		v.mu.Unlock()
		v.sendPointer(mask, ev.Position)
	case key.Event:
		v.handleKey(ev)
	}
}

func (v *viewer) releasePointerState() {
	v.mu.Lock()
	mask := v.pointerMask
	pos := v.pointerPos
	v.pointerMask = 0
	v.pointerInside = false
	v.mu.Unlock()
	if mask != 0 {
		v.sendPointer(0, pos)
	}
}

func (v *viewer) releasePressedKeys() {
	v.mu.Lock()
	client := v.client
	keys := make([]uint32, 0, len(v.pressedKeys))
	for keysym := range v.pressedKeys {
		keys = append(keys, keysym)
	}
	v.pressedKeys = map[uint32]bool{}
	v.mu.Unlock()
	if client == nil {
		return
	}
	for _, keysym := range keys {
		_ = client.SendKeyEvent(keysym, false)
	}
}

func (v *viewer) recordPointer(pos f32.Point, inside bool) {
	v.mu.Lock()
	v.pointerPos = pos
	v.pointerInside = inside
	if inside && v.fullScreen && v.autoHideToolbar && pos.Y <= 24 {
		v.toolbarShownUntil = time.Now().Add(4 * time.Second)
	}
	v.mu.Unlock()
}

func (v *viewer) sendPointer(mask byte, pos f32.Point) {
	v.mu.Lock()
	viewOnly := v.viewOnly
	rect := v.imageRect
	scale := v.scale
	client := v.client
	v.mu.Unlock()
	if viewOnly || client == nil {
		return
	}
	frameX, frameY, ok := mapPointerToFrame(pos, rect, scale)
	if !ok {
		return
	}
	_ = client.SendPointerEvent(mask, frameX, frameY)
}

func (v *viewer) handleKey(ev key.Event) {
	if v.aboutOpen {
		if ev.State == key.Press && (ev.Name == key.NameEscape || ev.Name == key.NameReturn || ev.Name == key.NameEnter) {
			v.aboutOpen = false
		}
		return
	}
	if v.toolsMenuOpen {
		if ev.State == key.Press && ev.Name == key.NameEscape {
			v.toolsMenuOpen = false
			v.sendKeysMenuOpen = false
		}
		return
	}
	if ev.Name == key.NameF11 && ev.Modifiers&(key.ModCtrl|key.ModAlt|key.ModSuper) == 0 {
		if ev.State == key.Press {
			now := time.Now()
			if v.lastFullscreenKey.IsZero() || now.Sub(v.lastFullscreenKey) > 250*time.Millisecond {
				v.lastFullscreenKey = now
				v.toggleFullscreen()
			}
		}
		return
	}
	keysym, ok := translateKeyEvent(ev, runtime.GOOS)
	if !ok {
		return
	}
	v.mu.Lock()
	viewOnly := v.viewOnly
	client := v.client
	send := false
	if client != nil && !viewOnly {
		if ev.State == key.Press {
			v.pressedKeys[keysym] = true
			send = true
		} else if v.pressedKeys[keysym] {
			delete(v.pressedKeys, keysym)
			send = true
		}
	}
	v.mu.Unlock()
	if !send || client == nil {
		return
	}
	_ = client.SendKeyEvent(keysym, ev.State == key.Press)
}

func (v *viewer) handleLocalClipboard(ev transfer.DataEvent) {
	reader := ev.Open()
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, maxViewerClipboard+1))
	if err != nil || len(data) > maxViewerClipboard {
		v.mu.Lock()
		v.sendClipActive = false
		v.mu.Unlock()
		return
	}
	text := normalizeClipboard(string(data))
	v.mu.Lock()
	manual := v.sendClipActive
	v.sendClipActive = false
	client := v.client
	mode := v.clipboardMode
	if !v.clipboardSeen {
		v.clipboardSeen = true
		v.lastSentClipboard = text
		if !manual {
			v.mu.Unlock()
			return
		}
	}
	if manual {
		if client == nil || text == "" || !clipboardAllowsSend(mode) {
			v.mu.Unlock()
			return
		}
		if text == v.lastSentClipboard {
			v.mu.Unlock()
			return
		}
		v.lastSentClipboard = text
		v.mu.Unlock()
		_ = client.SendClientCutText(text)
		return
	}
	if client == nil || text == v.lastLocalApplied || text == v.lastSentClipboard || !clipboardAllowsSend(mode) {
		v.mu.Unlock()
		return
	}
	v.lastSentClipboard = text
	v.mu.Unlock()
	_ = client.SendClientCutText(text)
}

func keyNameToKeysym(name key.Name) (uint32, bool) {
	if keysym, ok := specialKeyNameToKeysym(name); ok {
		return keysym, true
	}
	runes := []rune(string(name))
	if len(runes) == 1 {
		r := runes[0]
		if r == '\n' || r == '\r' {
			return 0xFF0D, true
		}
		return uint32(r), true
	}
	return 0, false
}

func specialKeyNameToKeysym(name key.Name) (uint32, bool) {
	switch name {
	case key.NameLeftArrow:
		return 0xFF51, true
	case key.NameRightArrow:
		return 0xFF53, true
	case key.NameUpArrow:
		return 0xFF52, true
	case key.NameDownArrow:
		return 0xFF54, true
	case key.NameReturn, key.NameEnter:
		return 0xFF0D, true
	case key.NameEscape:
		return 0xFF1B, true
	case key.NameHome:
		return 0xFF50, true
	case key.NameEnd:
		return 0xFF57, true
	case key.NameDeleteBackward:
		return 0xFF08, true
	case key.NameDeleteForward:
		return 0xFFFF, true
	case key.NamePageUp:
		return 0xFF55, true
	case key.NamePageDown:
		return 0xFF56, true
	case key.NameTab:
		return 0xFF09, true
	case key.NameSpace:
		return 0x0020, true
	case key.NameCtrl:
		return 0xFFE3, true
	case key.NameShift:
		return 0xFFE1, true
	case key.NameAlt:
		return 0xFFE9, true
	case key.NameSuper, key.NameCommand:
		return 0xFFEB, true
	case key.NameBack:
		return 0xFF08, true
	case key.NameF1:
		return 0xFFBE, true
	case key.NameF2:
		return 0xFFBF, true
	case key.NameF3:
		return 0xFFC0, true
	case key.NameF4:
		return 0xFFC1, true
	case key.NameF5:
		return 0xFFC2, true
	case key.NameF6:
		return 0xFFC3, true
	case key.NameF7:
		return 0xFFC4, true
	case key.NameF8:
		return 0xFFC5, true
	case key.NameF9:
		return 0xFFC6, true
	case key.NameF10:
		return 0xFFC7, true
	case key.NameF11:
		return 0xFFC8, true
	case key.NameF12:
		return 0xFFC9, true
	}
	return 0, false
}
