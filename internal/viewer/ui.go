package viewer

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/font/opentype"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/bangsmackpow/govnc/internal/buildinfo"
)

var (
	uiWindowBg        = color.NRGBA{R: 24, G: 24, B: 26, A: 255}
	uiBarBg           = color.NRGBA{R: 37, G: 37, B: 38, A: 255}
	uiCanvasBg        = color.NRGBA{R: 8, G: 10, B: 13, A: 255}
	uiStatusBg        = color.NRGBA{R: 27, G: 27, B: 30, A: 255}
	uiBrand           = color.NRGBA{R: 79, G: 193, B: 255, A: 255}
	uiText            = color.NRGBA{R: 235, G: 235, B: 240, A: 255}
	uiTextSoft        = color.NRGBA{R: 190, G: 195, B: 205, A: 255}
	uiLabel           = color.NRGBA{R: 200, G: 205, B: 214, A: 255}
	uiHint            = color.NRGBA{R: 130, G: 136, B: 146, A: 255}
	uiInfo            = color.NRGBA{R: 150, G: 156, B: 168, A: 255}
	uiViewOnly        = color.NRGBA{R: 255, G: 196, B: 100, A: 255}
	uiAccent          = color.NRGBA{R: 14, G: 99, B: 156, A: 255}
	uiAccentHover     = color.NRGBA{R: 17, G: 119, B: 187, A: 255}
	uiAccentPressed   = color.NRGBA{R: 12, G: 90, B: 145, A: 255}
	uiAccentDisabled  = color.NRGBA{R: 42, G: 70, B: 90, A: 255}
	uiButton          = color.NRGBA{R: 60, G: 60, B: 66, A: 255}
	uiButtonHover     = color.NRGBA{R: 80, G: 80, B: 88, A: 255}
	uiButtonPressed   = color.NRGBA{R: 60, G: 60, B: 66, A: 255}
	uiButtonDisabled  = color.NRGBA{R: 43, G: 43, B: 48, A: 255}
	uiDisabledText    = color.NRGBA{R: 130, G: 134, B: 142, A: 255}
	uiAccentDisabledT = color.NRGBA{R: 155, G: 168, B: 180, A: 255}
	uiInputBg         = color.NRGBA{R: 51, G: 51, B: 55, A: 255}
	uiInputDisabledBg = color.NRGBA{R: 43, G: 43, B: 48, A: 255}
	uiInputBorder     = color.NRGBA{R: 86, G: 86, B: 94, A: 255}
	uiBorder          = color.NRGBA{R: 72, G: 72, B: 80, A: 255}
	uiMenuBg          = color.NRGBA{R: 43, G: 43, B: 48, A: 255}
	uiMenuHover       = color.NRGBA{R: 14, G: 99, B: 156, A: 255}
	uiOverlay         = color.NRGBA{R: 5, G: 8, B: 12, A: 205}
	uiDialogBg        = color.NRGBA{R: 37, G: 37, B: 38, A: 255}
	uiShadow          = color.NRGBA{R: 0, G: 0, B: 0, A: 120}
)

func quoteTypefaceFamily(name string) string {
	if strings.ContainsAny(name, " ,'\"\\") {
		return strconv.Quote(name)
	}
	return name
}

func systemFontCandidates() []string {
	windowsFonts := filepath.Join(os.Getenv("WINDIR"), "Fonts")
	if strings.TrimSpace(os.Getenv("WINDIR")) == "" {
		windowsFonts = `C:\Windows\Fonts`
	}
	switch runtime.GOOS {
	case "windows":
		return []string{
			filepath.Join(windowsFonts, "segoeui.ttf"),
			filepath.Join(windowsFonts, "segoeuib.ttf"),
			filepath.Join(windowsFonts, "segoeuii.ttf"),
			filepath.Join(windowsFonts, "segoeuiz.ttf"),
		}
	case "darwin":
		return []string{
			"/System/Library/Fonts/SFNS.ttf",
			"/System/Library/Fonts/Helvetica.ttc",
			"/System/Library/Fonts/Supplemental/Arial.ttf",
		}
	default:
		return []string{
			"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
			"/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf",
			"/usr/share/fonts/truetype/liberation/LiberationSans-Regular.ttf",
			"/usr/share/fonts/truetype/liberation/LiberationSans-Bold.ttf",
			"/usr/share/fonts/truetype/noto/NotoSans-Regular.ttf",
			"/usr/share/fonts/truetype/noto/NotoSans-Bold.ttf",
			"/usr/share/fonts/truetype/ubuntu/Ubuntu-R.ttf",
			"/usr/share/fonts/truetype/ubuntu/Ubuntu-B.ttf",
			"/usr/share/fonts/TTF/DejaVuSans.ttf",
		}
	}
}

// newViewerTheme builds a compact dark desktop theme. It prefers the platform
// UI sans-serif font (Segoe UI on Windows) and always keeps the embedded Go
// fonts as a fallback.
func newViewerTheme() *material.Theme {
	theme := material.NewTheme()
	faces, families := loadUIFonts()
	theme.Shaper = text.NewShaper(text.WithCollection(faces))
	if len(families) > 0 {
		quoted := make([]string, 0, len(families))
		for _, family := range families {
			quoted = append(quoted, quoteTypefaceFamily(family))
		}
		theme.Face = font.Typeface(strings.Join(quoted, ", "))
	}
	theme.TextSize = 12.5
	theme.Palette = material.Palette{
		Fg:         uiText,
		Bg:         uiWindowBg,
		ContrastBg: uiAccent,
		ContrastFg: uiText,
	}
	return theme
}

func loadUIFonts() ([]font.FontFace, []string) {
	var faces []font.FontFace
	var families []string
	seen := map[string]bool{}
	add := func(face font.FontFace) {
		family := strings.TrimSpace(string(face.Font.Typeface))
		if family == "" {
			return
		}
		faces = append(faces, face)
		if !seen[family] {
			seen[family] = true
			families = append(families, family)
		}
	}
	for _, path := range systemFontCandidates() {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		parsed, err := opentype.ParseCollection(data)
		if err != nil {
			continue
		}
		for _, face := range parsed {
			family := strings.ToLower(string(face.Font.Typeface))
			if strings.Contains(family, "mono") || strings.Contains(family, "emoji") {
				continue
			}
			add(face)
		}
	}
	for _, face := range gofont.Collection() {
		add(face)
	}
	return faces, families
}

type uiButtonKind int

const (
	uiButtonSecondary uiButtonKind = iota
	uiButtonAccent
)

type uiButtonStyle struct {
	kind     uiButtonKind
	disabled bool
	minWidth unit.Dp
	height   unit.Dp
	textSize unit.Sp
	padH     unit.Dp
	padV     unit.Dp
	radius   unit.Dp
}

func (v *viewer) buttonColors(style uiButtonStyle, clickable *widget.Clickable) (bg, fg color.NRGBA) {
	hovered := clickable.Hovered()
	pressed := clickable.Pressed()
	if style.disabled {
		if style.kind == uiButtonAccent {
			return uiAccentDisabled, uiAccentDisabledT
		}
		return uiButtonDisabled, uiDisabledText
	}
	if style.kind == uiButtonAccent {
		switch {
		case pressed:
			return uiAccentPressed, color.NRGBA{A: 255, R: 255, G: 255, B: 255}
		case hovered:
			return uiAccentHover, color.NRGBA{A: 255, R: 255, G: 255, B: 255}
		default:
			return uiAccent, color.NRGBA{A: 255, R: 255, G: 255, B: 255}
		}
	}
	if hovered || pressed {
		return uiButtonHover, color.NRGBA{A: 255, R: 255, G: 255, B: 255}
	}
	return uiButton, color.NRGBA{A: 255, R: 255, G: 255, B: 255}
}

// button renders a compact flat WinForms-style button matching the original
// GoVNC viewer bar.
func (v *viewer) button(gtx layout.Context, clickable *widget.Clickable, label string, style uiButtonStyle) layout.Dimensions {
	bg, fg := v.buttonColors(style, clickable)
	macro := op.Record(gtx.Ops)
	measure := gtx
	measure.Constraints.Min = image.Point{}
	lbl := material.Label(v.theme, style.textSize, label)
	lbl.Color = fg
	lbl.MaxLines = 1
	lbl.Font.Weight = font.Normal
	dims := layout.Inset{
		Top: style.padV, Bottom: style.padV, Left: style.padH, Right: style.padH,
	}.Layout(measure, lbl.Layout)
	call := macro.Stop()
	size := dims.Size
	if minW := gtx.Dp(style.minWidth); size.X < minW {
		size.X = minW
	}
	if h := gtx.Dp(style.height); h > 0 && size.Y < h {
		size.Y = h
	}
	if size.X > gtx.Constraints.Max.X {
		size.X = gtx.Constraints.Max.X
	}
	if size.Y > gtx.Constraints.Max.Y {
		size.Y = gtx.Constraints.Max.Y
	}
	return clickable.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		semantic.Button.Add(gtx.Ops)
		rect := image.Rectangle{Max: size}
		radius := gtx.Dp(style.radius)
		defer clip.UniformRRect(rect, radius).Push(gtx.Ops).Pop()
		paint.Fill(gtx.Ops, bg)
		off := image.Pt((size.X-dims.Size.X)/2, (size.Y-dims.Size.Y)/2)
		defer op.Offset(off).Push(gtx.Ops).Pop()
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: size}
	})
}

func (v *viewer) barLabel(gtx layout.Context, label string, rightMargin unit.Dp) layout.Dimensions {
	gtx.Constraints.Min = image.Point{}
	lbl := material.Label(v.theme, unit.Sp(12.25), label)
	lbl.Color = uiLabel
	lbl.MaxLines = 1
	return layout.Inset{Right: rightMargin}.Layout(gtx, lbl.Layout)
}

// barEditor draws a dark single-line editor with a thin border. When disabled
// it is visually dimmed and read-only.
// editorInput processes events for an editor (including SubmitEvent when the
// user presses Enter) and lays out the editor with the theme's font.
func (v *viewer) editorInput(gtx layout.Context, e *widget.Editor, hint string, textColor, hintColor, selectionColor color.NRGBA) (layout.Dimensions, bool) {
	e.Submit = true
	submitted := false
	for {
		ev, ok := e.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			submitted = true
		}
	}
	textColorMacro := op.Record(gtx.Ops)
	paint.ColorOp{Color: textColor}.Add(gtx.Ops)
	textMaterial := textColorMacro.Stop()
	hintColorMacro := op.Record(gtx.Ops)
	paint.ColorOp{Color: hintColor}.Add(gtx.Ops)
	hintMaterial := hintColorMacro.Stop()
	selectColorMacro := op.Record(gtx.Ops)
	paint.ColorOp{Color: selectionColor}.Add(gtx.Ops)
	selectMaterial := selectColorMacro.Stop()

	var maxLines int
	if e.SingleLine {
		maxLines = 1
	}
	face := font.Font{Typeface: v.theme.Face}
	fontSize := unit.Sp(12.25)
	macro := op.Record(gtx.Ops)
	tl := widget.Label{
		Alignment:       e.Alignment,
		MaxLines:        maxLines,
		LineHeight:      e.LineHeight,
		LineHeightScale: e.LineHeightScale,
	}
	dims := tl.Layout(gtx, v.theme.Shaper, face, fontSize, hint, hintMaterial)
	hintCall := macro.Stop()
	if w := dims.Size.X; gtx.Constraints.Min.X < w {
		gtx.Constraints.Min.X = w
	}
	if h := dims.Size.Y; gtx.Constraints.Min.Y < h {
		gtx.Constraints.Min.Y = h
	}
	dims = e.Layout(gtx, v.theme.Shaper, face, fontSize, textMaterial, selectMaterial)
	if e.Len() == 0 {
		hintCall.Add(gtx.Ops)
	}
	return dims, submitted
}

func drawCheckMark(gtx layout.Context, at image.Point, col color.NRGBA) {
	width := float32(max(1, gtx.Dp(unit.Dp(1.5))))
	var path clip.Path
	path.Begin(gtx.Ops)
	path.MoveTo(f32.Pt(float32(at.X), float32(at.Y)+4))
	path.LineTo(f32.Pt(float32(at.X)+4, float32(at.Y)+8))
	path.LineTo(f32.Pt(float32(at.X)+11, float32(at.Y)-1))
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: path.End(), Width: width}.Op())
}

func drawRightArrow(gtx layout.Context, at image.Point, col color.NRGBA) {
	width := float32(max(1, gtx.Dp(unit.Dp(1.5))))
	var path clip.Path
	path.Begin(gtx.Ops)
	path.MoveTo(f32.Pt(float32(at.X), float32(at.Y)-4))
	path.LineTo(f32.Pt(float32(at.X)+4, float32(at.Y)))
	path.LineTo(f32.Pt(float32(at.X), float32(at.Y)+4))
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: path.End(), Width: width}.Op())
}

func (v *viewer) labelSize(gtx layout.Context, label string, size unit.Sp, weight font.Weight) image.Point {
	macro := op.Record(gtx.Ops)
	measure := gtx
	measure.Constraints = layout.Constraints{Min: image.Point{}, Max: gtx.Constraints.Max}
	lbl := material.Label(v.theme, size, label)
	lbl.Font.Weight = weight
	lbl.MaxLines = 1
	dims := lbl.Layout(measure)
	macro.Stop()
	return dims.Size
}

func (v *viewer) buttonSize(gtx layout.Context, label string, style uiButtonStyle) image.Point {
	macro := op.Record(gtx.Ops)
	measure := gtx
	measure.Constraints = layout.Constraints{Min: image.Point{}, Max: gtx.Constraints.Max}
	lbl := material.Label(v.theme, style.textSize, label)
	lbl.MaxLines = 1
	dims := layout.Inset{
		Top: style.padV, Bottom: style.padV, Left: style.padH, Right: style.padH,
	}.Layout(measure, lbl.Layout)
	macro.Stop()
	size := dims.Size
	if minW := gtx.Dp(style.minWidth); size.X < minW {
		size.X = minW
	}
	if h := gtx.Dp(style.height); h > 0 && size.Y < h {
		size.Y = h
	}
	return size
}

func (v *viewer) layoutControls(gtx layout.Context, connected bool) layout.Dimensions {
	v.mu.Lock()
	busy := v.connecting || connected
	reconnecting := !connected && !v.connecting && strings.HasPrefix(v.statusText, "Reconnecting")
	fit := v.fitMode
	fullScreen := v.fullScreen
	v.mu.Unlock()

	barW := gtx.Constraints.Max.X
	barH := gtx.Dp(unit.Dp(38))
	rowH := gtx.Dp(unit.Dp(26))
	y := (barH - rowH) / 2
	paint.FillShape(gtx.Ops, uiBarBg, clip.Rect(image.Rect(0, 0, barW, barH)).Op())

	// Hovering the bar keeps full-screen auto-hide chrome visible. Clicked is
	// drained before Layout because Clickable.Layout consumes clicks.
	_ = v.topBarHover.Clicked(gtx)
	hoverGTX := gtx
	hoverGTX.Constraints = layout.Constraints{Min: image.Pt(barW, barH), Max: image.Pt(barW, barH)}
	v.topBarHover.Layout(hoverGTX, func(gtx layout.Context) layout.Dimensions {
		return layout.Dimensions{Size: image.Pt(barW, barH)}
	})

	buttonBase := uiButtonStyle{
		kind: uiButtonSecondary, height: unit.Dp(26), textSize: unit.Sp(12.25),
		padH: unit.Dp(10), padV: unit.Dp(4), radius: unit.Dp(2),
	}
	connectStyle := buttonBase
	connectStyle.kind = uiButtonAccent
	connectStyle.disabled = busy
	disconnectStyle := buttonBase
	disconnectStyle.disabled = !busy && !reconnecting
	fitStyle := buttonBase
	fitStyle.disabled = !connected
	fitStyle.minWidth = 106

	connectText := "Connect"
	disconnectText := "Disconnect"
	if reconnecting {
		disconnectText = "Cancel"
	}
	fitText := "View: Fit"
	if !fit {
		fitText = "View: 1:1"
	}
	fullText := "Full screen (F11)"
	if fullScreen {
		fullText = "Exit full screen (F11)"
	}
	toolsText := "Tools ▾"

	brandSize := v.labelSize(gtx, "GoVNC", unit.Sp(17), font.Bold)
	hostLabelSize := v.labelSize(gtx, "Host", unit.Sp(12.25), font.Normal)
	portLabelSize := v.labelSize(gtx, "Port", unit.Sp(12.25), font.Normal)
	connectSize := v.buttonSize(gtx, connectText, connectStyle)
	disconnectSize := v.buttonSize(gtx, disconnectText, disconnectStyle)
	fitSize := v.buttonSize(gtx, fitText, fitStyle)
	fullSize := v.buttonSize(gtx, fullText, buttonBase)
	toolsSize := v.buttonSize(gtx, toolsText, buttonBase)

	padLeft := gtx.Dp(unit.Dp(10))
	padRight := gtx.Dp(unit.Dp(10))
	gap := gtx.Dp(unit.Dp(8))
	btnGap := gtx.Dp(6)
	brandRight := gtx.Dp(unit.Dp(10))
	labelRight := gtx.Dp(unit.Dp(4))
	sepW := gtx.Dp(unit.Dp(17))
	portW := gtx.Dp(unit.Dp(54))
	passwordW := gtx.Dp(146)

	fixed := padLeft + brandSize.X + brandRight + hostLabelSize.X + labelRight + gap +
		portLabelSize.X + labelRight + portW + gap + passwordW + gap +
		connectSize.X + btnGap + disconnectSize.X + btnGap + sepW +
		fitSize.X + btnGap + fullSize.X + btnGap + toolsSize.X + padRight
	hostW := gtx.Dp(unit.Dp(174))
	if avail := barW - fixed; avail < hostW {
		hostW = max(gtx.Dp(unit.Dp(84)), avail)
	}

	place := func(pos, maxSize image.Point, w layout.Widget) layout.Dimensions {
		child := gtx
		child.Constraints = layout.Constraints{Min: image.Point{}, Max: maxSize}
		off := op.Offset(pos).Push(gtx.Ops)
		dims := w(child)
		off.Pop()
		return dims
	}
	centeredLabel := func(pos, maxSize image.Point, label string, col color.NRGBA, size unit.Sp, weight font.Weight) {
		place(pos, maxSize, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = maxSize
			lbl := material.Label(v.theme, size, label)
			lbl.Color = col
			lbl.Font.Weight = weight
			lbl.MaxLines = 1
			return layout.Center.Layout(gtx, lbl.Layout)
		})
	}

	x := padLeft
	centeredLabel(image.Pt(x, y), image.Pt(brandSize.X, rowH), "GoVNC", uiBrand, unit.Sp(17), font.Bold)
	x += brandSize.X + brandRight
	centeredLabel(image.Pt(x, y), image.Pt(hostLabelSize.X, rowH), "Host", uiLabel, unit.Sp(12.25), font.Normal)
	x += hostLabelSize.X + labelRight
	place(image.Pt(x, y), image.Pt(hostW, rowH), func(gtx layout.Context) layout.Dimensions {
		return v.barEditorFixed(gtx, &v.hostEditor, "IP or hostname", hostW, rowH, !busy)
	})
	x += hostW + gap
	centeredLabel(image.Pt(x, y), image.Pt(portLabelSize.X, rowH), "Port", uiLabel, unit.Sp(12.25), font.Normal)
	x += portLabelSize.X + labelRight
	place(image.Pt(x, y), image.Pt(portW, rowH), func(gtx layout.Context) layout.Dimensions {
		return v.barEditorFixed(gtx, &v.portEditor, "5900", portW, rowH, !busy)
	})
	x += portW + gap
	place(image.Pt(x, y), image.Pt(passwordW, rowH), func(gtx layout.Context) layout.Dimensions {
		return v.barEditorFixed(gtx, &v.passwordEditor, "Password (optional)", passwordW, rowH, !busy)
	})
	x += passwordW + gap
	place(image.Pt(x, y), connectSize, func(gtx layout.Context) layout.Dimensions {
		return v.button(gtx, &v.connectBtn, connectText, connectStyle)
	})
	x += connectSize.X + btnGap
	place(image.Pt(x, y), disconnectSize, func(gtx layout.Context) layout.Dimensions {
		return v.button(gtx, &v.disconnectBtn, disconnectText, disconnectStyle)
	})
	x += disconnectSize.X + btnGap
	sepOff := op.Offset(image.Pt(x+gtx.Dp(unit.Dp(8)), y+gtx.Dp(unit.Dp(4)))).Push(gtx.Ops)
	paint.FillShape(gtx.Ops, uiBorder, clip.Rect(image.Rect(0, 0, max(1, gtx.Dp(unit.Dp(1))), gtx.Dp(unit.Dp(18)))).Op())
	sepOff.Pop()
	x += sepW
	place(image.Pt(x, y), fitSize, func(gtx layout.Context) layout.Dimensions {
		return v.button(gtx, &v.fitBtn, fitText, fitStyle)
	})
	x += fitSize.X + btnGap
	place(image.Pt(x, y), fullSize, func(gtx layout.Context) layout.Dimensions {
		return v.button(gtx, &v.fullScreenBtn, fullText, buttonBase)
	})
	x += fullSize.X + btnGap
	v.toolsBtnPos = image.Pt(x, y)
	v.toolsBtnSize = toolsSize
	place(image.Pt(x, y), toolsSize, func(gtx layout.Context) layout.Dimensions {
		return v.button(gtx, &v.toolsBtn, toolsText, buttonBase)
	})

	if v.hostSubmitted || v.portSubmitted || v.passwordSubmitted {
		v.hostSubmitted = false
		v.portSubmitted = false
		v.passwordSubmitted = false
		v.startConnectFromControls()
	}
	return layout.Dimensions{Size: image.Pt(barW, barH)}
}

// editorBox draws a dark text field for modal prompts, filling the width in
// gtx constraints (capped by the caller).
func (v *viewer) editorBox(gtx layout.Context, e *widget.Editor, hint string, width unit.Dp, password bool) layout.Dimensions {
	if password {
		e.Mask = '•'
	} else {
		e.Mask = 0
	}
	w := min(gtx.Constraints.Max.X, gtx.Dp(width))
	h := gtx.Dp(unit.Dp(30))
	size := image.Pt(w, h)
	rect := image.Rectangle{Max: size}
	paint.FillShape(gtx.Ops, uiInputBorder, clip.Rect(rect).Op())
	if rect.Dx() > 2 && rect.Dy() > 2 {
		paint.FillShape(gtx.Ops, uiInputBg, clip.Rect(rect.Inset(1)).Op())
	}
	padX := max(4, gtx.Dp(unit.Dp(7)))
	padY := max(4, gtx.Dp(unit.Dp(6)))
	innerW := max(1, w-2*padX)
	innerH := max(1, h-2*padY)
	inner := gtx
	inner.Constraints = layout.Constraints{Min: image.Pt(innerW, innerH), Max: image.Pt(innerW, innerH)}
	off := op.Offset(image.Pt(padX, padY)).Push(inner.Ops)
	defer off.Pop()
	if _, submitted := v.editorInput(inner, e, hint, uiText, uiHint, color.NRGBA{R: 14, G: 99, B: 156, A: 110}); submitted {
		v.promptEditorSubmit = true
	}
	return layout.Dimensions{Size: size}
}

// barEditorFixed is barEditor with an explicit pixel width.
func (v *viewer) barEditorFixed(gtx layout.Context, e *widget.Editor, hint string, widthPx, heightPx int, enabled bool) layout.Dimensions {
	w := min(widthPx, gtx.Constraints.Max.X)
	h := heightPx
	size := image.Pt(w, h)
	rect := image.Rectangle{Max: size}
	bg := uiInputBg
	fg := uiText
	hintColor := uiHint
	if !enabled {
		bg = uiInputDisabledBg
		fg = uiDisabledText
		hintColor = uiDisabledText
	}
	paint.FillShape(gtx.Ops, uiInputBorder, clip.Rect(rect).Op())
	if rect.Dx() > 2 && rect.Dy() > 2 {
		paint.FillShape(gtx.Ops, bg, clip.Rect(rect.Inset(1)).Op())
	}
	e.ReadOnly = !enabled
	padX := max(4, gtx.Dp(unit.Dp(5)))
	padY := max(3, gtx.Dp(unit.Dp(4)))
	innerW := max(1, w-2*padX)
	innerH := max(1, h-2*padY)
	inner := gtx
	inner.Constraints = layout.Constraints{
		Min: image.Pt(innerW, innerH),
		Max: image.Pt(innerW, innerH),
	}
	if !enabled {
		inner = inner.Disabled()
	}
	off := op.Offset(image.Pt(padX, padY)).Push(inner.Ops)
	defer off.Pop()
	if _, submitted := v.editorInput(inner, e, hint, fg, hintColor, color.NRGBA{R: 14, G: 99, B: 156, A: 110}); submitted {
		switch e {
		case &v.hostEditor:
			v.hostSubmitted = true
		case &v.portEditor:
			v.portSubmitted = true
		case &v.passwordEditor:
			v.passwordSubmitted = true
		}
	}
	return layout.Dimensions{Size: size}
}

const (
	menuSaveScreenshot = iota
	menuSendClipboardNow
	menuSendLocalClipboard
	menuReceiveRemoteClipboard
	menuViewOnly
	menuAutoReconnect
	menuSendKeys
	menuOpenScreenshots
	menuAbout
	menuIndicesCount
)

type menuEntry struct {
	index     int
	label     string
	checkable bool
	checked   bool
	disabled  bool
	separator bool
	submenu   bool
}

func (v *viewer) menuEntries(connected bool, hasFrame bool) []menuEntry {
	v.mu.Lock()
	viewOnly := v.viewOnly
	autoReconnect := v.autoReconnect
	clipboardMode := v.clipboardMode
	v.mu.Unlock()
	return []menuEntry{
		{index: menuSaveScreenshot, label: "Save screenshot", disabled: !connected || !hasFrame},
		{index: menuSendClipboardNow, label: "Send clipboard now", disabled: !connected},
		{separator: true},
		{index: menuSendLocalClipboard, label: "Send local clipboard", checkable: true, checked: clipboardAllowsSend(clipboardMode)},
		{index: menuReceiveRemoteClipboard, label: "Receive remote clipboard", checkable: true, checked: clipboardAllowsReceive(clipboardMode)},
		{separator: true},
		{index: menuViewOnly, label: "View only", checkable: true, checked: viewOnly},
		{index: menuAutoReconnect, label: "Auto-reconnect", checkable: true, checked: autoReconnect},
		{separator: true},
		{index: menuSendKeys, label: "Send keys", disabled: !connected, submenu: true},
		{index: menuOpenScreenshots, label: "Open screenshots folder"},
		{separator: true},
		{index: menuAbout, label: "About GoVNC"},
	}
}

const (
	submenuIndicesCount = 6
	submenuItemHeightDp = 25
	menuItemHeightDp    = 25
	menuSeparatorDp     = 7
	menuVerticalPadDp   = 4
	menuWidthDp         = 230
	submenuWidthDp      = 176
)

func menuRowsHeightPx(entries []menuEntry, itemH, sepH int) int {
	total := 0
	for _, entry := range entries {
		if entry.separator {
			total += sepH
		} else {
			total += itemH
		}
	}
	return total
}

// layoutToolsMenu draws the Tools dropdown and its Send keys submenu on top of
// everything else. It must be called last from the layout stack.
func (v *viewer) layoutToolsMenu(gtx layout.Context, connected, hasFrame bool) {
	if !v.toolsMenuOpen {
		return
	}
	// Dismiss clicks outside the menu.
	if v.menuDismissBtn.Clicked(gtx) {
		v.toolsMenuOpen = false
		v.sendKeysMenuOpen = false
		return
	}

	entries := v.menuEntries(connected, hasFrame)
	itemH := gtx.Dp(unit.Dp(menuItemHeightDp))
	sepH := gtx.Dp(unit.Dp(menuSeparatorDp))
	vpad := gtx.Dp(unit.Dp(menuVerticalPadDp))
	menuW := gtx.Dp(unit.Dp(menuWidthDp))
	panelH := menuRowsHeightPx(entries, itemH, sepH) + 2*vpad

	menuX := v.toolsBtnPos.X
	menuY := v.toolsBtnPos.Y + v.toolsBtnSize.Y + 1
	if menuX+menuW > gtx.Constraints.Max.X {
		menuX = max(0, gtx.Constraints.Max.X-menuW)
	}
	if menuY+panelH > gtx.Constraints.Max.Y {
		menuY = max(0, gtx.Constraints.Max.Y-panelH)
	}

	// Find the Send keys row's y offset for submenu placement.
	sendKeysRowY := vpad
	for _, entry := range entries {
		if entry.separator {
			sendKeysRowY += sepH
			continue
		}
		if entry.index == menuSendKeys {
			break
		}
		sendKeysRowY += itemH
	}

	// Full-window click eater behind the menu panel.
	layout.Stack{Alignment: layout.NW}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = gtx.Constraints.Max
			return v.menuDismissBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			off := op.Offset(image.Pt(menuX, menuY)).Push(gtx.Ops)
			defer off.Pop()
			panelSize := image.Pt(menuW, panelH)
			panelGTX := gtx
			panelGTX.Constraints = layout.Constraints{Min: image.Point{}, Max: panelSize}
			return v.menuBgBtn.Layout(panelGTX, func(gtx layout.Context) layout.Dimensions {
				rect := image.Rectangle{Max: panelSize}
				paint.FillShape(gtx.Ops, uiShadow, clip.Rect(rect.Add(image.Pt(2, 3))).Op())
				paint.FillShape(gtx.Ops, uiBorder, clip.UniformRRect(rect, gtx.Dp(unit.Dp(3))).Op(gtx.Ops))
				if rect.Dx() > 2 && rect.Dy() > 2 {
					paint.FillShape(gtx.Ops, uiMenuBg, clip.UniformRRect(rect.Inset(1), gtx.Dp(unit.Dp(2))).Op(gtx.Ops))
				}
				return layout.Dimensions{Size: panelSize}
			})
		}),
	)

	// Draw menu items relative to the panel.
	menuOff := op.Offset(image.Pt(menuX, menuY)).Push(gtx.Ops)
	y := vpad
	for _, entry := range entries {
		if entry.separator {
			sepOff := op.Offset(image.Pt(gtx.Dp(unit.Dp(7)), y+sepH/2)).Push(gtx.Ops)
			paint.FillShape(gtx.Ops, uiBorder, clip.Rect(image.Rect(0, 0, menuW-gtx.Dp(unit.Dp(14)), max(1, gtx.Dp(unit.Dp(1))))).Op())
			sepOff.Pop()
			y += sepH
			continue
		}
		rowY := y
		y += itemH
		rowOff := op.Offset(image.Pt(0, rowY)).Push(gtx.Ops)
		rowGTX := gtx
		rowGTX.Constraints = layout.Constraints{Min: image.Point{}, Max: image.Pt(menuW, itemH)}
		clickable := &v.menuItems[entry.index]
		clicked := clickable.Clicked(rowGTX)
		hovered := clickable.Hovered()
		pressed := clickable.Pressed()
		if hovered && entry.index == menuSendKeys && !entry.disabled {
			v.sendKeysMenuOpen = true
		} else if (hovered || pressed) && entry.index != menuSendKeys && v.sendKeysMenuOpen {
			v.sendKeysMenuOpen = false
		}
		clickable.Layout(rowGTX, func(gtx layout.Context) layout.Dimensions {
			rect := image.Rectangle{Max: image.Pt(menuW, itemH)}
			if (hovered || pressed) && !entry.disabled {
				paint.FillShape(gtx.Ops, uiMenuHover, clip.Rect(rect.Inset(1)).Op())
			}
			if entry.checkable && entry.checked {
				drawCheckMark(gtx, image.Pt(gtx.Dp(unit.Dp(10)), itemH/2-gtx.Dp(unit.Dp(2))), uiText)
			}
			fg := uiText
			if entry.disabled {
				fg = uiDisabledText
			}
			labelGTX := gtx
			labelGTX.Constraints = layout.Constraints{Min: image.Point{}, Max: image.Pt(menuW-gtx.Dp(unit.Dp(28)), itemH)}
			lbl := material.Label(v.theme, unit.Sp(12.25), entry.label)
			lbl.Color = fg
			lbl.MaxLines = 1
			off := op.Offset(image.Pt(gtx.Dp(unit.Dp(26)), 0)).Push(gtx.Ops)
			layout.Center.Layout(labelGTX, lbl.Layout)
			off.Pop()
			if entry.submenu {
				drawRightArrow(gtx, image.Pt(menuW-gtx.Dp(unit.Dp(14)), itemH/2), fg)
			}
			return layout.Dimensions{Size: image.Pt(menuW, itemH)}
		})
		rowOff.Pop()
		if clicked && !entry.disabled {
			v.handleMenuItem(entry.index, gtx, connected)
			if entry.index != menuSendKeys {
				v.toolsMenuOpen = false
				v.sendKeysMenuOpen = false
				break
			}
		}
	}
	menuOff.Pop()

	if !v.toolsMenuOpen {
		return
	}

	if v.sendKeysMenuOpen && connected {
		subW := gtx.Dp(unit.Dp(submenuWidthDp))
		subEntries := make([]menuEntry, 0, len(sendKeyShortcuts)+1)
		for i, shortcut := range sendKeyShortcuts {
			subEntries = append(subEntries, menuEntry{index: i, label: shortcut.Label})
		}
		// Insert separator before the Windows key entry to mirror the legacy menu.
		if len(subEntries) > 1 {
			last := subEntries[len(subEntries)-1]
			subEntries[len(subEntries)-1] = menuEntry{separator: true}
			subEntries = append(subEntries, last)
		}
		subH := menuRowsHeightPx(subEntries, itemH, sepH) + 2*vpad
		subX := menuX + menuW - 1
		if subX+subW > gtx.Constraints.Max.X {
			subX = menuX - subW + 1
		}
		subY := menuY + sendKeysRowY - vpad
		if subY+subH > gtx.Constraints.Max.Y {
			subY = max(0, gtx.Constraints.Max.Y-subH)
		}
		// Submenu panel click eater.
		subOff := op.Offset(image.Pt(subX, subY)).Push(gtx.Ops)
		defer subOff.Pop()
		subSize := image.Pt(subW, subH)
		subPanelGTX := gtx
		subPanelGTX.Constraints = layout.Constraints{Min: image.Point{}, Max: subSize}
		v.submenuBgBtn.Layout(subPanelGTX, func(gtx layout.Context) layout.Dimensions {
			rect := image.Rectangle{Max: subSize}
			paint.FillShape(gtx.Ops, uiShadow, clip.Rect(rect.Add(image.Pt(2, 3))).Op())
			paint.FillShape(gtx.Ops, uiBorder, clip.UniformRRect(rect, gtx.Dp(unit.Dp(3))).Op(gtx.Ops))
			if rect.Dx() > 2 && rect.Dy() > 2 {
				paint.FillShape(gtx.Ops, uiMenuBg, clip.UniformRRect(rect.Inset(1), gtx.Dp(unit.Dp(2))).Op(gtx.Ops))
			}
			return layout.Dimensions{Size: subSize}
		})
		sy := vpad
		for _, entry := range subEntries {
			if entry.separator {
				sepOff := op.Offset(image.Pt(gtx.Dp(unit.Dp(7)), sy+sepH/2)).Push(gtx.Ops)
				paint.FillShape(gtx.Ops, uiBorder, clip.Rect(image.Rect(0, 0, subW-gtx.Dp(unit.Dp(14)), max(1, gtx.Dp(unit.Dp(1))))).Op())
				sepOff.Pop()
				sy += sepH
				continue
			}
			rowY := sy
			sy += itemH
			rowOff := op.Offset(image.Pt(0, rowY)).Push(gtx.Ops)
			rowGTX := gtx
			rowGTX.Constraints = layout.Constraints{Min: image.Point{}, Max: image.Pt(subW, itemH)}
			clickable := &v.keysMenuItems[entry.index]
			clicked := clickable.Clicked(rowGTX)
			hovered := clickable.Hovered()
			pressed := clickable.Pressed()
			clickable.Layout(rowGTX, func(gtx layout.Context) layout.Dimensions {
				rect := image.Rectangle{Max: image.Pt(subW, itemH)}
				if hovered || pressed {
					paint.FillShape(gtx.Ops, uiMenuHover, clip.Rect(rect.Inset(1)).Op())
				}
				lbl := material.Label(v.theme, unit.Sp(12.25), entry.label)
				lbl.Color = uiText
				lbl.MaxLines = 1
				labelGTX := gtx
				labelGTX.Constraints = layout.Constraints{Min: image.Point{}, Max: image.Pt(subW-gtx.Dp(unit.Dp(18)), itemH)}
				off := op.Offset(image.Pt(gtx.Dp(unit.Dp(12)), 0)).Push(gtx.Ops)
				layout.Center.Layout(labelGTX, lbl.Layout)
				off.Pop()
				return layout.Dimensions{Size: image.Pt(subW, itemH)}
			})
			rowOff.Pop()
			if clicked {
				if entry.index >= 0 && entry.index < len(sendKeyShortcuts) {
					v.sendShortcut(sendKeyShortcuts[entry.index].Keysyms)
				}
				v.toolsMenuOpen = false
				v.sendKeysMenuOpen = false
				return
			}
		}
	}
}

func (v *viewer) handleMenuItem(index int, gtx layout.Context, connected bool) {
	switch index {
	case menuSaveScreenshot:
		v.saveScreenshot()
	case menuSendClipboardNow:
		if connected {
			v.requestClipboardSend(gtx)
		}
	case menuSendLocalClipboard:
		v.toggleClipboardSend()
	case menuReceiveRemoteClipboard:
		v.toggleClipboardReceive()
	case menuViewOnly:
		v.toggleViewOnly()
	case menuAutoReconnect:
		v.toggleAutoReconnect()
	case menuSendKeys:
		v.sendKeysMenuOpen = true
	case menuOpenScreenshots:
		if err := openScreenshotsFolder(); err != nil {
			v.setNotice("Could not open screenshots folder: " + err.Error())
		}
	case menuAbout:
		v.aboutOpen = true
		v.sendKeysMenuOpen = false
	}
}

func (v *viewer) layoutStatusBar(gtx layout.Context, connected, viewOnly bool, infoText string) layout.Dimensions {
	barW := gtx.Constraints.Max.X
	barH := gtx.Dp(unit.Dp(27))
	paint.FillShape(gtx.Ops, uiStatusBg, clip.Rect(image.Rect(0, 0, barW, barH)).Op())
	v.mu.Lock()
	status := v.statusText
	errText := v.errorText
	v.mu.Unlock()
	if errText != "" {
		status += " · " + errText
	}
	drawText := func(text string, col color.NRGBA, x, maxWidth int, alignRight bool) {
		if text == "" || maxWidth <= 0 {
			return
		}
		macro := op.Record(gtx.Ops)
		measure := gtx
		measure.Constraints = layout.Constraints{Min: image.Point{}, Max: image.Pt(maxWidth, barH)}
		lbl := material.Label(v.theme, unit.Sp(11.5), text)
		lbl.Color = col
		lbl.MaxLines = 1
		dims := lbl.Layout(measure)
		call := macro.Stop()
		drawX := x
		if alignRight {
			drawX = x - dims.Size.X
		}
		drawY := max(0, (barH-dims.Size.Y)/2)
		off := op.Offset(image.Pt(drawX, drawY)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
	}
	leftMax := barW - gtx.Dp(unit.Dp(24))
	if infoText != "" {
		infoCol := uiInfo
		if viewOnly {
			infoCol = uiViewOnly
		}
		infoWidth := v.labelSize(gtx, infoText, unit.Sp(11.5), font.Normal).X
		infoX := barW - gtx.Dp(unit.Dp(8))
		drawText(infoText, infoCol, infoX, max(0, barW-gtx.Dp(unit.Dp(16))), true)
		leftMax = max(0, infoX-infoWidth-gtx.Dp(unit.Dp(12)))
	}
	drawText(status, uiTextSoft, gtx.Dp(unit.Dp(9)), max(0, leftMax-gtx.Dp(unit.Dp(9))), false)
	return layout.Dimensions{Size: image.Pt(barW, barH)}
}

func (v *viewer) statusInfo(connected, viewOnly bool, frame *image.RGBA, telemetryText string) string {
	if !connected {
		if viewOnly {
			return "VIEW ONLY"
		}
		return ""
	}
	var parts []string
	if viewOnly {
		parts = append(parts, "VIEW ONLY")
	}
	v.mu.Lock()
	client := v.client
	v.mu.Unlock()
	if client != nil {
		w, h := client.Width(), client.Height()
		if w > 0 && h > 0 {
			parts = append(parts, strconv.Itoa(w)+" × "+strconv.Itoa(h))
		}
		if enc := strings.TrimSpace(client.LastEncoding()); enc != "" {
			parts = append(parts, enc)
		}
		if strings.TrimSpace(client.TLSFingerprint()) != "" {
			parts = append(parts, "TLS")
		}
	} else if frame != nil && !frame.Bounds().Empty() {
		parts = append(parts, strconv.Itoa(frame.Bounds().Dx())+" × "+strconv.Itoa(frame.Bounds().Dy()))
	}
	if telemetryText != "" {
		parts = append(parts, telemetryText)
	}
	return strings.Join(parts, "  ·  ")
}

func (v *viewer) layoutToast(gtx layout.Context, text string, bottomInset int) {
	if strings.TrimSpace(text) == "" {
		return
	}
	lbl := material.Label(v.theme, unit.Sp(12), text)
	lbl.Color = uiText
	lbl.MaxLines = 2
	macro := op.Record(gtx.Ops)
	measure := gtx
	measure.Constraints = layout.Constraints{
		Min: image.Point{},
		Max: image.Pt(max(0, gtx.Constraints.Max.X-gtx.Dp(unit.Dp(80))), gtx.Constraints.Max.Y),
	}
	dims := layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Top: unit.Dp(7), Bottom: unit.Dp(7)}.Layout(measure, lbl.Layout)
	call := macro.Stop()
	size := dims.Size
	x := max(0, (gtx.Constraints.Max.X-size.X)/2)
	y := max(0, gtx.Constraints.Max.Y-bottomInset-size.Y)
	rect := image.Rectangle{Max: size}
	defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
	paint.FillShape(gtx.Ops, uiShadow, clip.Rect(rect.Add(image.Pt(2, 3))).Op())
	paint.FillShape(gtx.Ops, uiBorder, clip.UniformRRect(rect, gtx.Dp(unit.Dp(4))).Op(gtx.Ops))
	if rect.Dx() > 2 && rect.Dy() > 2 {
		paint.FillShape(gtx.Ops, uiMenuBg, clip.UniformRRect(rect.Inset(1), gtx.Dp(unit.Dp(3))).Op(gtx.Ops))
	}
	call.Add(gtx.Ops)
}

func (v *viewer) layoutAbout(gtx layout.Context) {
	if !v.aboutOpen {
		return
	}
	if v.aboutOKBtn.Clicked(gtx) || v.aboutBgBtn.Clicked(gtx) {
		v.aboutOpen = false
		return
	}
	layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = gtx.Constraints.Max
			return v.aboutBgBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				defer clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops).Pop()
				paint.Fill(gtx.Ops, uiOverlay)
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			width := min(gtx.Constraints.Max.X-gtx.Dp(unit.Dp(24)), gtx.Dp(unit.Dp(520)))
			gtx.Constraints.Min.X = width
			gtx.Constraints.Max.X = width
			macro := op.Record(gtx.Ops)
			dims := layout.Inset{
				Left: unit.Dp(22), Right: unit.Dp(22), Top: unit.Dp(18), Bottom: unit.Dp(16),
			}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return v.uiLabel(gtx, unit.Sp(24), "GoVNC", uiBrand, font.Bold)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.Y = gtx.Dp(unit.Dp(2))
						return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(2)))}
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(1), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return v.uiLabel(gtx, unit.Sp(12), "Version "+buildinfo.Version, uiInfo, font.Normal)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Bottom: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return v.uiLabel(gtx, unit.Sp(13), "Portable, no-install VNC viewer", uiTextSoft, font.Normal)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						h := max(1, gtx.Dp(unit.Dp(1)))
						paint.FillShape(gtx.Ops, uiBorder, clip.Rect(image.Rect(0, 0, gtx.Constraints.Max.X, h)).Op())
						return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, h)}
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						details := "Cross-platform RFB 3.3 / 3.7 / 3.8 viewer\n" +
							"ZRLE, Hextile, Raw, CopyRect and RRE encodings\n" +
							"VNC Authentication and VeNCrypt TLS\n" +
							"Bidirectional clipboard, fit/1:1 view, full screen, screenshots"
						lbl := material.Label(v.theme, unit.Sp(12), details)
						lbl.Color = color.NRGBA{R: 205, G: 210, B: 220, A: 255}
						lbl.LineHeightScale = 1.35
						return layout.Inset{Top: unit.Dp(14), Bottom: unit.Dp(18)}.Layout(gtx, lbl.Layout)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceEnd}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return v.button(gtx, &v.aboutOKBtn, "OK", uiButtonStyle{
									kind: uiButtonAccent, minWidth: 88, height: unit.Dp(30),
									textSize: unit.Sp(12.25), padH: unit.Dp(10), padV: unit.Dp(4), radius: unit.Dp(2),
								})
							}),
						)
					}),
				)
			})
			call := macro.Stop()
			rect := image.Rectangle{Max: dims.Size}
			defer clip.UniformRRect(rect, gtx.Dp(unit.Dp(5))).Push(gtx.Ops).Pop()
			paint.Fill(gtx.Ops, uiDialogBg)
			call.Add(gtx.Ops)
			return dims
		}),
	)
}

func (v *viewer) uiLabel(gtx layout.Context, size unit.Sp, text string, col color.NRGBA, weight font.Weight) layout.Dimensions {
	lbl := material.Label(v.theme, size, text)
	lbl.Color = col
	lbl.Font.Weight = weight
	return lbl.Layout(gtx)
}
