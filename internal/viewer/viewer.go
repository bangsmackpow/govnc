// Package viewer implements the cross-platform Gio GoVNC viewer window.
package viewer

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/font/gofont"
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

	"github.com/bangsmackpow/govnc/internal/buildinfo"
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
	viewOnlyBtn    widget.Clickable
	clipboardBtn   widget.Clickable
	sendClipBtn    widget.Clickable
	fullScreenBtn  widget.Clickable
	screenshotBtn  widget.Clickable
	sendKeysBtn    widget.Clickable
	autoHideBtn    widget.Clickable
	shortcutBtns   []widget.Clickable
	sendKeysOpen   bool

	promptUserEditor     widget.Editor
	promptPasswordEditor widget.Editor
	promptOKBtn          widget.Clickable
	promptCancelBtn      widget.Clickable
	promptTrustBtn       widget.Clickable
	promptReq            *promptRequest
	promptJustOpened     bool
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
	autoHideToolbar   bool
	toolbarShownUntil time.Time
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
		autoHideToolbar: prefs.AutoHideToolbar,
		prefsPath:       prefsPath,
		statusText:      "Disconnected",
		promptCh:        make(chan promptRequest, 4),
		done:            make(chan struct{}),
		shortcutBtns:    make([]widget.Clickable, len(sendKeyShortcuts)),
	}
	if v.clipboardMode == "" {
		v.clipboardMode = "both"
	}
	v.theme = material.NewTheme()
	v.theme.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	v.theme.Palette = material.Palette{
		Fg:         color.NRGBA{R: 235, G: 239, B: 244, A: 255},
		Bg:         color.NRGBA{R: 20, G: 23, B: 28, A: 255},
		ContrastBg: color.NRGBA{R: 34, G: 211, B: 238, A: 255},
		ContrastFg: color.NRGBA{R: 4, G: 16, B: 24, A: 255},
	}
	v.theme.TextSize = 13
	v.hostEditor.SingleLine = true
	v.portEditor.SingleLine = true
	v.userEditor.SingleLine = true
	v.passwordEditor.SingleLine = true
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
		winOpts := []app.Option{app.Title("GoVNC " + buildinfo.Version), app.Size(unit.Dp(1100), unit.Dp(740))}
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

func (v *viewer) beginAttempt(settings *connectSettings, gen uint64, attempt int) {
	v.mu.Lock()
	if gen != v.gen || v.connected || v.connecting {
		v.mu.Unlock()
		return
	}
	v.connecting = true
	v.errorText = ""
	if attempt > 0 {
		v.statusText = fmt.Sprintf("Reconnecting (attempt %d)…", attempt)
	} else {
		v.statusText = "Connecting…"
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
	v.pendingClipboard = ""
	v.hasPendingClip = false
	v.clipboardSeen = false
	v.lastSentClipboard = ""
	v.lastLocalApplied = ""
	v.telemetry = telemetryTracker{}
	v.telemetryText = ""
	v.toolbarShownUntil = time.Time{}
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
	v.statusText = fmt.Sprintf("Connected · %s", client.SecurityDescription())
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
	if gen != v.gen {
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
		stale := gen != v.gen
		v.mu.Unlock()
		if stale {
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
	v.telemetry = telemetryTracker{}
	v.telemetryText = ""
	v.statusText = "Disconnected"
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
	if v.sendClipBtn.Clicked(gtx) {
		v.mu.Lock()
		v.sendClipActive = true
		v.mu.Unlock()
		gtx.Execute(clipboard.ReadCmd{Tag: &v.clipboardTag})
	}
	if v.connectBtn.Clicked(gtx) {
		v.startConnectFromControls()
	}
	if v.disconnectBtn.Clicked(gtx) {
		v.disconnect()
	}
	if v.fitBtn.Clicked(gtx) {
		v.mu.Lock()
		v.fitMode = !v.fitMode
		v.mu.Unlock()
		v.persistPreferences()
	}
	if v.viewOnlyBtn.Clicked(gtx) {
		v.mu.Lock()
		v.viewOnly = !v.viewOnly
		v.mu.Unlock()
		v.persistPreferences()
	}
	if v.clipboardBtn.Clicked(gtx) {
		v.mu.Lock()
		v.clipboardMode = cycleClipboardMode(v.clipboardMode)
		v.mu.Unlock()
		v.persistPreferences()
	}
	if v.fullScreenBtn.Clicked(gtx) {
		v.toggleFullscreen()
	}
	if v.screenshotBtn.Clicked(gtx) {
		v.saveScreenshot()
	}
	if v.sendKeysBtn.Clicked(gtx) {
		v.sendKeysOpen = !v.sendKeysOpen
	}
	if v.autoHideBtn.Clicked(gtx) {
		v.toggleAutoHideToolbar()
	}
	if v.sendKeysOpen {
		for i := range sendKeyShortcuts {
			if v.shortcutBtns[i].Clicked(gtx) {
				v.sendShortcut(sendKeyShortcuts[i].Keysyms)
				v.sendKeysOpen = false
				break
			}
		}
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
	connected := v.connected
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
	fullScreen := v.fullScreen
	autoHide := v.autoHideToolbar
	pointerInside := v.pointerInside
	pointerY := v.pointerPos.Y
	shownUntil := v.toolbarShownUntil
	v.mu.Unlock()
	showChrome := toolbarChromeVisible(fullScreen && connected, autoHide, pointerInside, pointerY, time.Now(), shownUntil)
	if hasPending {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(pending))})
	}
	if connected && clipboardAllowsSend(clipMode) && time.Since(v.lastPoll) >= 500*time.Millisecond {
		v.lastPoll = time.Now()
		gtx.Execute(clipboard.ReadCmd{Tag: &v.clipboardTag})
	}

	paint.Fill(gtx.Ops, color.NRGBA{R: 20, G: 23, B: 28, A: 255})

	layout.Stack{}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !showChrome {
						return layout.Dimensions{}
					}
					return v.layoutControls(gtx, connected)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !showChrome {
						return layout.Dimensions{}
					}
					v.mu.Lock()
					status := v.statusText
					errText := v.errorText
					notice := v.noticeText
					v.mu.Unlock()
					if errText != "" {
						status += " · " + errText
					} else if notice != "" {
						status += " · " + notice
					} else if connected && telemetryText != "" {
						status += " · " + telemetryText
					}
					statusLabel := material.Label(v.theme, unit.Sp(11), status)
					statusLabel.Color = color.NRGBA{R: 148, G: 163, B: 184, A: 255}
					return layout.Inset{Left: 12, Right: 12, Top: 4, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return statusLabel.Layout(gtx)
					})
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return v.layoutCanvas(gtx, frame, frameVersion, connected)
				}),
			)
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			if v.promptReq == nil {
				return layout.Dimensions{}
			}
			v.layoutPrompt(gtx)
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
	if v.promptJustOpened {
		v.promptJustOpened = false
		if req.kind == promptCredentials {
			gtx.Execute(key.FocusCmd{Tag: &v.promptUserEditor})
		} else if req.kind == promptPassword {
			gtx.Execute(key.FocusCmd{Tag: &v.promptPasswordEditor})
		}
	}

	layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			defer clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops).Pop()
			paint.Fill(gtx.Ops, color.NRGBA{R: 5, G: 8, B: 12, A: 205})
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(560)))
			macro := op.Record(gtx.Ops)
			dims := v.promptContent(gtx, req)
			call := macro.Stop()
			rect := image.Rectangle{Max: dims.Size}
			defer clip.RRect{Rect: rect, NW: 8, NE: 8, SE: 8, SW: 8}.Push(gtx.Ops).Pop()
			paint.Fill(gtx.Ops, color.NRGBA{R: 28, G: 32, B: 41, A: 255})
			call.Add(gtx.Ops)
			return dims
		}),
	)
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
	label := material.Label(v.theme, unit.Sp(15), text)
	label.Color = color.NRGBA{R: 103, G: 232, B: 249, A: 255}
	return layout.Inset{Bottom: unit.Dp(10)}.Layout(gtx, label.Layout)
}

func (v *viewer) promptDetail(gtx layout.Context, text string) layout.Dimensions {
	label := material.Label(v.theme, unit.Sp(11), text)
	label.Color = color.NRGBA{R: 190, G: 198, B: 212, A: 255}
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
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if trustBtn != nil {
				return material.Button(v.theme, trustBtn, primary).Layout(gtx)
			}
			return material.Button(v.theme, primaryBtn, primary).Layout(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return material.Button(v.theme, &v.promptCancelBtn, cancel).Layout(gtx)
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
							dims := v.promptEditorWidth(gtx, &v.promptPasswordEditor, "Password", true)
							if v.promptPasswordEditor.Submit {
								v.promptPasswordEditor.Submit = false
								v.submitPrompt(req)
							}
							return dims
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
							dims := v.promptEditorWidth(gtx, &v.promptPasswordEditor, "Password", true)
							if v.promptPasswordEditor.Submit {
								v.promptPasswordEditor.Submit = false
								v.submitPrompt(req)
							}
							return dims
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

func (v *viewer) editorBox(gtx layout.Context, e *widget.Editor, hint string, width unit.Dp, password bool) layout.Dimensions {
	if password {
		e.Mask = '•'
	}
	return layout.Stack{}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				style := material.Editor(v.theme, e, hint)
				style.TextSize = unit.Sp(12)
				style.Color = color.NRGBA{R: 235, G: 239, B: 244, A: 255}
				style.HintColor = color.NRGBA{R: 120, G: 130, B: 145, A: 255}
				return style.Layout(gtx)
			})
		}),
	)
}

func (v *viewer) layoutControls(gtx layout.Context, connected bool) layout.Dimensions {
	return layout.Inset{Left: 10, Right: 10, Top: 8, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical, Spacing: layout.SpaceEnd}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceEnd}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							label := material.Label(v.theme, unit.Sp(11), "GoVNC")
							label.Color = color.NRGBA{R: 103, G: 232, B: 249, A: 255}
							return label.Layout(gtx)
						})
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return v.editorBox(gtx, &v.hostEditor, "Host / IP (or host:port)", 320, false)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Max.X = gtx.Dp(unit.Dp(70))
						return v.editorBox(gtx, &v.portEditor, "5900", 70, false)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Max.X = gtx.Dp(unit.Dp(90))
						return v.editorBox(gtx, &v.userEditor, "Username", 90, false)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Max.X = gtx.Dp(unit.Dp(110))
						return v.editorBox(gtx, &v.passwordEditor, "Password", 110, true)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return material.Button(v.theme, &v.connectBtn, "Connect").Layout(gtx)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return material.Button(v.theme, &v.disconnectBtn, "Disconnect").Layout(gtx)
						})
					}),
				)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				v.mu.Lock()
				fit := v.fitMode
				viewOnly := v.viewOnly
				clip := v.clipboardMode
				fullScreen := v.fullScreen
				autoHide := v.autoHideToolbar
				v.mu.Unlock()
				fitLabel := "View: Fit"
				if !fit {
					fitLabel = "View: 1:1"
				}
				viewLabel := "View only: off"
				if viewOnly {
					viewLabel = "View only: on"
				}
				fullLabel := "Full screen"
				if fullScreen {
					fullLabel = "Windowed"
				}
				autoHideLabel := "Auto-hide: on"
				if !autoHide {
					autoHideLabel = "Auto-hide: off"
				}
				return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceEnd}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return material.Button(v.theme, &v.fitBtn, fitLabel).Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return material.Button(v.theme, &v.viewOnlyBtn, viewLabel).Layout(gtx)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return material.Button(v.theme, &v.clipboardBtn, "Clipboard: "+clip).Layout(gtx)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return material.Button(v.theme, &v.sendClipBtn, "Send clipboard").Layout(gtx)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return material.Button(v.theme, &v.fullScreenBtn, fullLabel).Layout(gtx)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return material.Button(v.theme, &v.screenshotBtn, "Screenshot").Layout(gtx)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return material.Button(v.theme, &v.sendKeysBtn, "Send keys").Layout(gtx)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return material.Button(v.theme, &v.autoHideBtn, autoHideLabel).Layout(gtx)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						label := "F11 toggles full screen"
						if !connected {
							label = "Not connected"
						}
						style := material.Label(v.theme, unit.Sp(11), label)
						style.Color = color.NRGBA{R: 120, G: 132, B: 150, A: 255}
						return layout.Inset{Left: unit.Dp(10), Top: unit.Dp(10)}.Layout(gtx, style.Layout)
					}),
				)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !v.sendKeysOpen {
					return layout.Dimensions{}
				}
				children := make([]layout.FlexChild, 0, len(sendKeyShortcuts)+1)
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					style := material.Label(v.theme, unit.Sp(11), "Send key combination:")
					style.Color = color.NRGBA{R: 148, G: 163, B: 184, A: 255}
					return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, style.Layout)
				}))
				for i, shortcut := range sendKeyShortcuts {
					i, shortcut := i, shortcut
					children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(6), Top: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return material.Button(v.theme, &v.shortcutBtns[i], shortcut.Label).Layout(gtx)
						})
					}))
				}
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, children...)
			}),
		)
	})
}

func (v *viewer) layoutCanvas(gtx layout.Context, frame *image.RGBA, frameVersion uint64, connected bool) layout.Dimensions {
	// Declare input area.
	event.Op(gtx.Ops, &v.canvasTag)
	defer clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops).Pop()

	for {
		e, ok := gtx.Event(
			pointer.Filter{Target: &v.canvasTag, Kinds: pointer.Press | pointer.Release | pointer.Move | pointer.Drag | pointer.Scroll | pointer.Enter | pointer.Leave},
			key.FocusFilter{Target: &v.canvasTag},
			key.Filter{Focus: &v.canvasTag},
		)
		if !ok {
			break
		}
		v.handleCanvasEvent(gtx, e)
	}

	// Paint background.
	paint.Fill(gtx.Ops, color.NRGBA{R: 8, G: 10, B: 13, A: 255})
	if frame == nil || frame.Bounds().Empty() {
		label := material.Label(v.theme, unit.Sp(16), "Enter a host or open a govnc:// link to connect")
		label.Color = color.NRGBA{R: 148, G: 163, B: 184, A: 255}
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return label.Layout(gtx)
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
	switch ev := e.(type) {
	case pointer.Event:
		switch ev.Kind {
		case pointer.Leave:
			v.mu.Lock()
			v.pointerInside = false
			v.mu.Unlock()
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
			mask := v.pointerMask
			if ev.Scroll.Y > 0 {
				mask |= 8 // wheel up (RFB button 4)
			} else if ev.Scroll.Y < 0 {
				mask |= 16 // wheel down (RFB button 5)
			}
			v.sendPointer(mask, ev.Position)
			if mask != v.pointerMask {
				v.sendPointer(v.pointerMask, ev.Position)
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
		v.pointerMask = mask
		v.sendPointer(mask, ev.Position)
	case key.Event:
		v.handleKey(ev)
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
	if ev.Name == key.NameF11 {
		if ev.State == key.Press {
			v.toggleFullscreen()
		}
		return
	}
	v.mu.Lock()
	viewOnly := v.viewOnly
	client := v.client
	v.mu.Unlock()
	if viewOnly || client == nil {
		return
	}
	keysym, ok := keyNameToKeysym(ev.Name)
	if !ok {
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
