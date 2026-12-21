// Package viewer implements the cross-platform Gio GoVNC viewer window.
package viewer

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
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

	mu                sync.Mutex
	client            *rfb.Client
	frame             *image.RGBA
	frameOp           paint.ImageOp
	frameVersion      uint64
	connecting        bool
	connected         bool
	statusText        string
	errorText         string
	fitMode           bool
	viewOnly          bool
	clipboardMode     string
	imageRect         image.Rectangle
	scale             float32
	imageOffset       f32.Point
	pointerMask       byte
	cursor            *rfb.CursorImage
	pendingClipboard  string
	canvasTag         struct{}
	clipboardTag      struct{}
	sendClipActive    bool
	lastSentClipboard string
}

// Run starts the Gio event loop. It does not return until the window closes.
func Run(opts Options) error {
	v := &viewer{
		opts:          opts,
		fitMode:       true,
		viewOnly:      opts.ViewOnly,
		clipboardMode: opts.ClipboardMode,
		statusText:    "Disconnected",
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

	go func() {
		window := new(app.Window)
		v.w = window
		window.Option(app.Title("GoVNC "+buildinfo.Version), app.Size(unit.Dp(1100), unit.Dp(740)))
		if opts.AutoConnect {
			go v.connect()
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
			v.disconnect()
			return e.Err
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			v.layout(gtx)
			e.Frame(gtx.Ops)
		}
	}
}

func (v *viewer) setStatus(status string) {
	v.mu.Lock()
	v.statusText = status
	v.mu.Unlock()
	if v.w != nil {
		v.w.Invalidate()
	}
}

func (v *viewer) setError(err error) {
	v.mu.Lock()
	if err != nil {
		v.errorText = err.Error()
	} else {
		v.errorText = ""
	}
	v.mu.Unlock()
	if v.w != nil {
		v.w.Invalidate()
	}
}

func (v *viewer) connect() {
	v.mu.Lock()
	if v.connecting || v.connected {
		v.mu.Unlock()
		return
	}
	v.connecting = true
	v.errorText = ""
	v.statusText = "Connecting…"
	v.mu.Unlock()
	if v.w != nil {
		v.w.Invalidate()
	}

	opts := v.opts
	inHost := strings.TrimSpace(v.hostEditor.Text())
	inPort := strings.TrimSpace(v.portEditor.Text())
	inUser := v.userEditor.Text()
	inPassword := v.passwordEditor.Text()
	relayURL := opts.RelayURL
	if relayURL == "" {
		port := 5900
		if inPort != "" {
			var parsed int
			_, err := fmt.Sscanf(inPort, "%d", &parsed)
			if err != nil || parsed < 1 || parsed > 65535 {
				v.finishConnect(nil, errors.New("port must be a number between 1 and 65535"))
				return
			}
			port = parsed
		}
		host, port, err := endpoint.Parse(inHost, port)
		if err != nil {
			v.finishConnect(nil, err)
			return
		}
		opts.Host = host
		opts.Port = port
	}
	opts.HasUsername = inUser != ""
	opts.Username = inUser
	opts.HasPassword = inPassword != ""
	opts.Password = inPassword
	if opts.HasPassword && !opts.HasUsername && !strings.Contains(opts.RelayURL, "#") && inPassword != "" {
		opts.HasPassword = true
	}
	client, err := rfb.Dial(context.Background(), rfb.Options{
		Host:               opts.Host,
		Port:               opts.Port,
		RelayURL:           relayURL,
		TrustedFingerprint: opts.TLSFingerprint,
		Username:           opts.Username,
		Password:           opts.Password,
		HasUsername:        opts.HasUsername,
		HasPassword:        opts.HasPassword,
		Shared:             opts.Shared,
		ConnectTimeout:     10 * time.Second,
		HandshakeTimeout:   15 * time.Second,
	})
	if err != nil {
		v.finishConnect(nil, err)
		return
	}
	v.finishConnect(client, nil)
	if client != nil {
		go v.readLoop(client)
	}
}

func (v *viewer) finishConnect(client *rfb.Client, err error) {
	v.mu.Lock()
	v.connecting = false
	if client != nil {
		v.client = client
		v.connected = true
		v.errorText = ""
		v.statusText = fmt.Sprintf("Connected · %s", client.SecurityDescription())
	} else if err != nil {
		v.errorText = err.Error()
		v.statusText = "Disconnected"
	}
	v.mu.Unlock()
	if v.w != nil {
		v.w.Invalidate()
	}
}

func (v *viewer) readLoop(client *rfb.Client) {
	for {
		message, err := client.ReadServerMessage()
		if err != nil {
			v.onDisconnected(client, err)
			return
		}
		switch message.Type {
		case "update", "cursor":
			if message.Cursor != nil {
				v.mu.Lock()
				v.cursor = message.Cursor
				v.mu.Unlock()
			}
			if frame := client.Framebuffer(); frame != nil {
				v.mu.Lock()
				v.frame = frame
				v.frameVersion++
				v.mu.Unlock()
			}
			if v.w != nil {
				v.w.Invalidate()
			}
		case "clipboard":
			if v.clipboardMode == "both" || v.clipboardMode == "receive" || v.clipboardMode == "" {
				v.mu.Lock()
				v.pendingClipboard = message.Clipboard
				v.mu.Unlock()
				if v.w != nil {
					v.w.Invalidate()
				}
			}
		case "bell":
			// No audible bell in the Go viewer yet.
		}
	}
}

func (v *viewer) onDisconnected(client *rfb.Client, err error) {
	v.mu.Lock()
	if v.client == client {
		v.client = nil
		v.connected = false
		v.statusText = "Disconnected"
		if err != nil && !errors.Is(err, io.EOF) {
			v.errorText = err.Error()
		}
	}
	v.mu.Unlock()
	if v.w != nil {
		v.w.Invalidate()
	}
}

func (v *viewer) disconnect() {
	v.mu.Lock()
	client := v.client
	v.client = nil
	v.connected = false
	v.connecting = false
	v.statusText = "Disconnected"
	v.mu.Unlock()
	if client != nil {
		_ = client.Close()
	}
	if v.w != nil {
		v.w.Invalidate()
	}
}

func (v *viewer) layout(gtx layout.Context) {
	// Keep the viewer focused for keyboard/mouse capture once connected.
	if v.sendClipBtn.Clicked(gtx) {
		v.mu.Lock()
		v.sendClipActive = true
		v.mu.Unlock()
		gtx.Execute(clipboard.ReadCmd{Tag: &v.clipboardTag})
	}
	if v.connectBtn.Clicked(gtx) {
		go v.connect()
	}
	if v.disconnectBtn.Clicked(gtx) {
		v.disconnect()
	}
	if v.fitBtn.Clicked(gtx) {
		v.mu.Lock()
		v.fitMode = !v.fitMode
		v.mu.Unlock()
	}
	if v.viewOnlyBtn.Clicked(gtx) {
		v.mu.Lock()
		v.viewOnly = !v.viewOnly
		v.mu.Unlock()
	}
	if v.clipboardBtn.Clicked(gtx) {
		v.mu.Lock()
		switch v.clipboardMode {
		case "both":
			v.clipboardMode = "receive"
		case "receive":
			v.clipboardMode = "off"
		default:
			v.clipboardMode = "both"
		}
		v.mu.Unlock()
	}
	if e, ok := gtx.Event(transfer.TargetFilter{Target: &v.clipboardTag, Type: "application/text"}); ok {
		if data, ok := e.(transfer.DataEvent); ok {
			v.handleLocalClipboard(data)
		}
	}
	v.mu.Lock()
	pending := v.pendingClipboard
	v.pendingClipboard = ""
	connected := v.connected
	frame := v.frame
	frameVersion := v.frameVersion
	v.mu.Unlock()
	if pending != "" {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(pending))})
	}

	paint.Fill(gtx.Ops, color.NRGBA{R: 20, G: 23, B: 28, A: 255})

	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return v.layoutControls(gtx, connected)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			v.mu.Lock()
			status := v.statusText
			errText := v.errorText
			v.mu.Unlock()
			if errText != "" {
				status += " · " + errText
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
				v.mu.Unlock()
				fitLabel := "View: Fit"
				if !fit {
					fitLabel = "View: 1:1"
				}
				viewLabel := "View only: off"
				if viewOnly {
					viewLabel = "View only: on"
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
				)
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
			pointer.Filter{Target: &v.canvasTag, Kinds: pointer.Press | pointer.Release | pointer.Move | pointer.Drag | pointer.Scroll},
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
	v.mu.Unlock()

	defer op.Offset(image.Pt(offX, offY)).Push(gtx.Ops).Pop()
	defer clip.Rect(image.Rectangle{Max: image.Pt(drawW, drawH)}).Push(gtx.Ops).Pop()
	imgOp := paint.NewImageOp(frame)
	imgOp.Filter = paint.FilterLinear
	trans := f32.AffineId().Scale(f32.Point{}, f32.Pt(scale, scale))
	defer op.Affine(trans).Push(gtx.Ops).Pop()
	imgOp.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	_ = frameVersion
	_ = connected
	return layout.Dimensions{Size: gtx.Constraints.Max}
}

func (v *viewer) handleCanvasEvent(gtx layout.Context, e event.Event) {
	switch ev := e.(type) {
	case pointer.Event:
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

func (v *viewer) sendPointer(mask byte, pos f32.Point) {
	v.mu.Lock()
	viewOnly := v.viewOnly
	rect := v.imageRect
	scale := v.scale
	client := v.client
	v.mu.Unlock()
	if viewOnly || client == nil || rect.Empty() || scale <= 0 {
		return
	}
	relX := int(pos.X) - rect.Min.X
	relY := int(pos.Y) - rect.Min.Y
	if relX < 0 || relY < 0 || relX >= rect.Dx() || relY >= rect.Dy() {
		return
	}
	frameX := int(float32(relX) / scale)
	frameY := int(float32(relY) / scale)
	_ = client.SendPointerEvent(mask, frameX, frameY)
}

func (v *viewer) handleKey(ev key.Event) {
	v.mu.Lock()
	viewOnly := v.viewOnly
	client := v.client
	v.mu.Unlock()
	if viewOnly || client == nil {
		return
	}
	if ev.Name == "F11" {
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
	data, err := io.ReadAll(io.LimitReader(reader, 1024*1024+1))
	if err != nil || len(data) > 1024*1024 {
		return
	}
	text := string(data)
	v.mu.Lock()
	client := v.client
	receiveOnly := v.clipboardMode == "receive" || v.clipboardMode == "off"
	last := v.lastSentClipboard
	v.lastSentClipboard = text
	v.sendClipActive = false
	v.mu.Unlock()
	if client == nil || receiveOnly || text == last {
		return
	}
	_ = client.SendClientCutText(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"))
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
	case key.NameSuper:
		return 0xFFEB, true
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
