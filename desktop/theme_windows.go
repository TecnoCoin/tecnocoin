//go:build windows

package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"image/png"
	"os"
	"sync"
	"syscall"

	"github.com/lxn/walk"
	"github.com/lxn/win"
)

// This theme is a port of the browser interface that shipped with the desktop
// app (web/style.css). The palette, the type scale, the radii and the component
// shapes come from that file; anything Win32 cannot draw exactly is noted in
// the code where it happens.

var (
	colBg       = walk.RGB(0x0B, 0x0E, 0x21) // --bg
	colPanel    = walk.RGB(0x17, 0x20, 0x41) // --panel
	colPanelHi  = walk.RGB(0x1D, 0x28, 0x50) // --panel2
	colCard     = walk.RGB(0x1A, 0x24, 0x48) // midpoint of the panel gradient
	colBorder   = walk.RGB(0x28, 0x32, 0x5C) // --line
	colText     = walk.RGB(0xEE, 0xF1, 0xFF) // --text
	colMuted    = walk.RGB(0x9A, 0xA4, 0xCC) // --muted
	colAccent   = walk.RGB(0xFF, 0xA1, 0x1D) // --orange
	colAccent2  = walk.RGB(0xFF, 0xB8, 0x4D) // --orange2
	colAmber    = walk.RGB(0xFF, 0xB8, 0x4D) // pills and warnings
	colRed      = walk.RGB(0xFF, 0x5F, 0x6D) // --red
	colGreen    = walk.RGB(0x38, 0xD3, 0x9F) // --green
	colInput    = walk.RGB(0x0E, 0x14, 0x30) // inputs and log
	colCode     = walk.RGB(0xCD, 0xD6, 0xFF) // code text
	colLogText  = walk.RGB(0xA8, 0xB3, 0xDD) // log text
	colDanger   = walk.RGB(0x3A, 0x15, 0x24) // danger button background
	colDangerB  = walk.RGB(0x5C, 0x22, 0x33) // danger border
	colDangerT  = walk.RGB(0xFF, 0x9A, 0xA4) // danger text
	colOnOrange = walk.RGB(0x1A, 0x12, 0x04)
)

var (
	brushMu    sync.Mutex
	brushCache = make(map[walk.Color]walk.Brush)
)

// brush returns a cached solid brush for a colour; brushes are GDI objects, so
// they are created once and reused.
func brush(c walk.Color) walk.Brush {
	brushMu.Lock()
	defer brushMu.Unlock()
	if b, ok := brushCache[c]; ok {
		return b
	}
	b, err := walk.NewSolidColorBrush(c)
	if err != nil {
		return nil
	}
	brushCache[c] = b
	return b
}

func pen1(c walk.Color) walk.Pen {
	if p, err := walk.NewCosmeticPen(walk.PenSolid, c); err == nil {
		return p
	}
	return nil
}

// Type scale from style.css, converted from pixels to points at 96 dpi:
// 22px title, 17px card title, 14px body and buttons, 12.5px small, 11.5px mono,
// 44px balance.
var (
	fontOnce                                           sync.Once
	fontTitle, fontCard, fontBody, fontSmall, fontBold *walk.Font
	fontMono, fontBalance                              *walk.Font
)

func initFonts() {
	fontOnce.Do(func() {
		fontTitle, _ = walk.NewFont("Segoe UI", 16, walk.FontBold)
		fontCard, _ = walk.NewFont("Segoe UI", 13, walk.FontBold)
		fontBody, _ = walk.NewFont("Segoe UI", 10, 0)
		fontSmall, _ = walk.NewFont("Segoe UI", 9, 0)
		fontBold, _ = walk.NewFont("Segoe UI", 10, walk.FontBold)
		fontMono, _ = walk.NewFont("Consolas", 9, 0)
		fontBalance, _ = walk.NewFont("Segoe UI", 33, walk.FontBold)
	})
}

// ---------- custom drawn widget ----------
//
// walk has no owner-draw button and no way to colour a native one, so the
// window draws its own pills, buttons and cards. This is a plain Win32 child
// window whose WM_PAINT calls back into Go.

const customBoxClass = "TecnoCoin_Box_Class"

var customBoxClassOnce sync.Once

type customBox struct {
	walk.WidgetBase
	paintFn func(*walk.Canvas, walk.Rectangle) error
	onClick func()
	ideal   walk.Size
	grow    bool
}

func newCustomBox(parent walk.Container, paintFn func(*walk.Canvas, walk.Rectangle) error) (*customBox, error) {
	return newSizedBox(parent, walk.Size{}, false, paintFn)
}

// newSizedBox creates a custom-painted child window whose layout size is fixed
// to ideal, in native pixels. grow lets it take extra horizontal space, which
// only the full-width primary buttons and the hairlines do.
func newSizedBox(parent walk.Container, ideal walk.Size, grow bool, paintFn func(*walk.Canvas, walk.Rectangle) error) (*customBox, error) {
	customBoxClassOnce.Do(func() {
		walk.MustRegisterWindowClass(customBoxClass)
	})
	cb := &customBox{paintFn: paintFn, ideal: ideal, grow: grow}
	if err := walk.InitWidget(cb, parent, customBoxClass, win.WS_VISIBLE, 0); err != nil {
		return nil, err
	}
	return cb, nil
}

// CreateLayoutItem is what walk asks a widget for while laying out its parent.
// Returning walk.NewGreedyLayoutItem here was the bug behind the giant pills
// and buttons: a greedy item reports 100x100 and ignores the size the control
// asked for. Every custom control now reports one exact size and never asks for
// more, except the few that are told to grow horizontally.
func (cb *customBox) CreateLayoutItem(ctx *walk.LayoutContext) walk.LayoutItem {
	flags := walk.ShrinkableHorz | walk.ShrinkableVert
	if cb.grow {
		flags |= walk.GrowableHorz
	}
	return &fixedLayoutItem{ideal: cb.ideal, flags: flags}
}

// fixedLayoutItem reports one exact size, in native pixels.
type fixedLayoutItem struct {
	walk.LayoutItemBase
	ideal walk.Size
	flags walk.LayoutFlags
}

func (li *fixedLayoutItem) LayoutFlags() walk.LayoutFlags { return li.flags }
func (li *fixedLayoutItem) IdealSize() walk.Size          { return li.ideal }
func (li *fixedLayoutItem) MinSize() walk.Size            { return li.ideal }
func (li *fixedLayoutItem) HeightForWidth(width int) int  { return li.ideal.Height }
func (li *fixedLayoutItem) HasHeightForWidth() bool       { return false }

// setIdeal resizes the control and asks its parent to lay out again.
func (cb *customBox) setIdeal(w, h int) {
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	if cb.ideal.Width == w && cb.ideal.Height == h {
		return
	}
	cb.ideal = walk.Size{Width: w, Height: h}
	// Belt and braces: the layout item reports this size, and the widget's own
	// min/max say the same, so no box layout can stretch a pill or squash a
	// button. Growable controls keep their height and take the spare width.
	if cb.grow {
		_ = cb.SetMinMaxSize(walk.Size{Width: w, Height: h}, walk.Size{Height: h})
	} else {
		_ = cb.SetMinMaxSize(walk.Size{Width: w, Height: h}, walk.Size{Width: w, Height: h})
	}
	if p := cb.Parent(); p != nil {
		p.RequestLayout()
	}
	cb.repaint()
}

func (cb *customBox) WndProc(hwnd win.HWND, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case win.WM_PAINT:
		var ps win.PAINTSTRUCT
		if hdc := win.BeginPaint(hwnd, &ps); hdc != 0 {
			cb.paintBuffered(hdc)
			win.EndPaint(hwnd, &ps)
		}
		return 0

	case win.WM_ERASEBKGND:
		// Everything is painted in WM_PAINT from an offscreen bitmap, so the
		// background must never be erased first: that erase is the flicker.
		return 1

	case win.WM_LBUTTONUP:
		if cb.onClick != nil {
			cb.onClick()
			return 0
		}

	case win.WM_SETCURSOR:
		if cb.onClick != nil {
			if cur := win.LoadCursor(0, win.MAKEINTRESOURCE(win.IDC_HAND)); cur != 0 {
				win.SetCursor(cur)
				return 1
			}
		}
	}

	return cb.WidgetBase.WndProc(hwnd, msg, wParam, lParam)
}

// paintBuffered paints into an offscreen bitmap and blits the result in one go,
// so a repaint never shows the background before the control.
func (cb *customBox) paintBuffered(hdc win.HDC) {
	defer func() {
		_ = recover()
	}()
	if cb.paintFn == nil {
		return
	}
	b := cb.ClientBounds()
	if b.Width <= 0 || b.Height <= 0 {
		return
	}
	bmp, err := walk.NewBitmap(walk.Size{Width: b.Width, Height: b.Height})
	if err != nil {
		return
	}
	defer bmp.Dispose()
	c, err := walk.NewCanvasFromImage(bmp)
	if err != nil {
		return
	}
	defer c.Dispose()
	if err := cb.paintFn(c, walk.Rectangle{Width: b.Width, Height: b.Height}); err != nil {
		return
	}
	win.BitBlt(hdc, 0, 0, int32(b.Width), int32(b.Height), c.HDC(), 0, 0, win.SRCCOPY)
}

// repaint asks Windows to redraw this control without erasing its background
// first, which is what stops a status change from flashing the bar.
func (cb *customBox) repaint() {
	if cb == nil || cb.Handle() == 0 {
		return
	}
	win.InvalidateRect(cb.Handle(), nil, false)
}

// dumpPNG paints this control into a bitmap and writes it to disk, so the
// pixels a caption should be in can be checked on the machine that has the real
// fonts. It changes nothing on screen.
func (cb *customBox) dumpPNG(path string) error {
	if cb == nil || cb.paintFn == nil {
		return fmt.Errorf("no paint function")
	}
	b := cb.ClientBounds()
	if b.Width <= 0 || b.Height <= 0 {
		return fmt.Errorf("empty control")
	}
	bmp, err := walk.NewBitmap(walk.Size{Width: b.Width, Height: b.Height})
	if err != nil {
		return err
	}
	defer bmp.Dispose()
	c, err := walk.NewCanvasFromImage(bmp)
	if err != nil {
		return err
	}
	if err := cb.paintFn(c, walk.Rectangle{Width: b.Width, Height: b.Height}); err != nil {
		c.Dispose()
		return err
	}
	c.Dispose()
	img, err := bmp.ToImage()
	if err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

// ---------- text measurement ----------
//
// walk's Canvas.MeasureTextPixels came back with numbers that did not match what
// the window paints (a 9 pt caption measured 30 px tall), which is what made the
// pills and the buttons the wrong size. These helpers ask GDI directly, with a
// font built exactly the way walk builds the one it paints with, so the number
// measured is the number drawn.

type fontSpec struct {
	family string
	size   int
	bold   bool
}

var (
	specTitle = fontSpec{"Segoe UI", 16, true}
	specCard  = fontSpec{"Segoe UI", 13, true}
	specBody  = fontSpec{"Segoe UI", 10, false}
	specSmall = fontSpec{"Segoe UI", 9, false}
	specBold  = fontSpec{"Segoe UI", 10, true}
	specMono  = fontSpec{"Consolas", 9, false}
)

var (
	measureDPI   int
	specHandles  = map[fontSpec]win.HFONT{}
	specHandlesM sync.Mutex
)

func handleFor(spec fontSpec) win.HFONT {
	specHandlesM.Lock()
	defer specHandlesM.Unlock()
	if h, ok := specHandles[spec]; ok {
		return h
	}
	dpi := measureDPI
	if dpi <= 0 {
		dpi = 96
	}
	var lf win.LOGFONT
	lf.LfHeight = -win.MulDiv(int32(spec.size), int32(dpi), 72)
	if spec.bold {
		lf.LfWeight = win.FW_BOLD
	} else {
		lf.LfWeight = win.FW_NORMAL
	}
	lf.LfCharSet = win.DEFAULT_CHARSET
	lf.LfOutPrecision = win.OUT_TT_PRECIS
	lf.LfClipPrecision = win.CLIP_DEFAULT_PRECIS
	lf.LfQuality = win.CLEARTYPE_QUALITY
	lf.LfPitchAndFamily = win.VARIABLE_PITCH | win.FF_SWISS
	copy(lf.LfFaceName[:], syscall.StringToUTF16(spec.family))
	h := win.CreateFontIndirect(&lf)
	specHandles[spec] = h
	return h
}

// textSizeOf measures a string in native pixels with the given font.
func textSizeOf(spec fontSpec, str string) walk.Size {
	if str == "" {
		return walk.Size{}
	}
	fallback := walk.Size{Width: len([]rune(str)) * (spec.size*3/4 + 1), Height: spec.size + 5}
	h := handleFor(spec)
	if h == 0 {
		return fallback
	}
	hdc := win.GetDC(0)
	if hdc == 0 {
		return fallback
	}
	defer win.ReleaseDC(0, hdc)
	old := win.SelectObject(hdc, win.HGDIOBJ(h))
	var sz win.SIZE
	u := syscall.StringToUTF16(str)
	win.GetTextExtentPoint32(hdc, &u[0], int32(len(u)-1), &sz)
	win.SelectObject(hdc, old)
	if sz.CX <= 0 || sz.CY <= 0 {
		return fallback
	}
	return walk.Size{Width: int(sz.CX), Height: int(sz.CY)}
}

// ---------- paint helpers (all in 96 dpi units) ----------

func paintBox(c *walk.Canvas, b walk.Rectangle, fill, border walk.Color, radius int) {
	if fill != 0 {
		if br := brush(fill); br != nil {
			_ = c.FillRoundedRectangle(br, b, walk.Size{Width: radius, Height: radius})
		}
	}
	if border != 0 {
		if p := pen1(border); p != nil {
			_ = c.DrawRoundedRectangle(p, b, walk.Size{Width: radius, Height: radius})
		}
	}
}

var (
	paintFailM    sync.Mutex
	paintFailures int
)

// paintText draws text with GDI directly, using the same font handle the
// measurement used, so what is measured is exactly what is drawn. walk's
// Canvas.DrawText converts the rectangle through the canvas DPI, which is one
// more place for a caption to land outside its control.
func paintText(c *walk.Canvas, s string, spec fontSpec, col walk.Color, b walk.Rectangle, format walk.DrawTextFormat) {
	if s == "" || c == nil {
		return
	}
	hdc := c.HDC()
	if hdc == 0 {
		return
	}
	h := handleFor(spec)
	if h == 0 {
		return
	}
	oldFont := win.SelectObject(hdc, win.HGDIOBJ(h))
	oldCol := win.SetTextColor(hdc, win.COLORREF(col))
	oldBk := win.SetBkMode(hdc, win.TRANSPARENT)
	r := win.RECT{
		Left:   int32(b.X),
		Top:    int32(b.Y),
		Right:  int32(b.X + b.Width),
		Bottom: int32(b.Y + b.Height),
	}
	u := syscall.StringToUTF16(s)
	if win.DrawTextEx(hdc, &u[0], int32(len(u)-1), &r, uint32(format), nil) == 0 {
		// Never leave a control blank: fall back to the stock UI font and write
		// the reason to the log.
		if stock := win.GetStockObject(win.DEFAULT_GUI_FONT); stock != 0 {
			win.SelectObject(hdc, stock)
			win.DrawTextEx(hdc, &u[0], int32(len(u)-1), &r, uint32(format), nil)
		}
		paintFailM.Lock()
		paintFailures++
		n := paintFailures
		paintFailM.Unlock()
		if n <= 6 {
			slog.Stage("paint: DrawTextEx failed for %q at %dx%d", s, r.Right-r.Left, r.Bottom-r.Top)
		}
	}
	win.SetBkMode(hdc, oldBk)
	win.SetTextColor(hdc, oldCol)
	win.SelectObject(hdc, oldFont)
}

func paintDot(c *walk.Canvas, x, y, d int, col walk.Color) {
	if br := brush(col); br != nil {
		_ = c.FillEllipse(br, walk.Rectangle{X: x, Y: y, Width: d, Height: d})
	}
}

// ---------- pills ----------

// statusPill is the header badge from the web interface: a rounded pill with a
// coloured dot, a caption and a value. Its width is computed from the text it
// actually holds, so it hugs its content the way the web pill does.
type statusPill struct {
	box      *customBox
	title    string
	value    string
	dot      walk.Color
	minWidth int
}

func newStatusPill(parent walk.Container, title string, minWidth int) (*statusPill, error) {
	p := &statusPill{title: title, dot: colMuted, minWidth: minWidth}
	box, err := newSizedBox(parent, walk.Size{Height: 30}, false, func(c *walk.Canvas, b walk.Rectangle) error {
		// The header row hands every control its full height, so the pill draws
		// its own height, centred, and keeps the padding it was designed with.
		// Drawing against the row height is what squeezed the value into an
		// ellipsis.
		h := b.Height
		if p.box != nil && p.box.ideal.Height > 0 && p.box.ideal.Height < h {
			h = p.box.ideal.Height
		}
		y := b.Y + (b.Height-h)/2
		// radius 999px in the web version: half the height here.
		paintBox(c, walk.Rectangle{X: b.X, Y: y, Width: b.Width, Height: h}, colPanel, colBorder, h/2)
		pad := h / 3
		x := b.X + pad
		d := h / 5
		if d < 5 {
			d = 5
		}
		paintDot(c, x, y+(h-d)/2, d, p.dot)
		x += d + h/4
		tw := textSizeOf(specSmall, p.title)
		paintText(c, p.title, specSmall, colMuted,
			walk.Rectangle{X: x, Y: y, Width: tw.Width + 2, Height: h},
			walk.TextSingleLine|walk.TextVCenter)
		x += tw.Width + h/4
		vw := b.X + b.Width - pad - x
		if vw < 8 {
			vw = 8
		}
		paintText(c, p.value, specBold, colText,
			walk.Rectangle{X: x, Y: y, Width: vw, Height: h},
			walk.TextSingleLine|walk.TextVCenter|walk.TextEndEllipsis)
		return nil
	})
	if err != nil {
		return nil, err
	}
	p.box = box
	p.resize()
	return p, nil
}

// resize makes the pill exactly as wide as its dot, caption and value.
func (p *statusPill) resize() {
	if p == nil || p.box == nil {
		return
	}
	t := textSizeOf(specSmall, p.title)
	v := textSizeOf(specBold, p.value)
	h := t.Height
	if v.Height > h {
		h = v.Height
	}
	h += 12
	pad := h / 3
	// caption and value measured separately, plus the dot and the gaps the
	// paint uses, plus a couple of pixels so the value never ends in an ellipsis
	w := pad + h/5 + h/4 + t.Width + h/4 + v.Width + pad + 4
	if w < p.minWidth {
		w = p.minWidth
	}
	p.box.setIdeal(w, h)
}

func (p *statusPill) set(value string, dot walk.Color) {
	if p == nil || p.box == nil {
		return
	}
	if p.value == value && p.dot == dot {
		return
	}
	p.value, p.dot = value, dot
	p.resize()
	p.box.repaint()
}

func (p *statusPill) SetVisible(v bool) {
	if p != nil && p.box != nil {
		p.box.SetVisible(v)
	}
}

// navItem is kept from the earlier layout. The web interface has no sidebar, so
// nothing creates these any more; the type stays because the window struct and
// its relabel loop still mention it.
type navItem struct {
	box    *customBox
	key    string
	title  string
	active bool
}

func newNavItem(parent walk.Container, key, title string, onPick func()) (*navItem, error) {
	n := &navItem{key: key, title: title}
	box, err := newSizedBox(parent, walk.Size{Width: 176, Height: 38}, false, func(c *walk.Canvas, b walk.Rectangle) error {
		if n.active {
			paintBox(c, b, colPanelHi, 0, 8)
		}
		col := colMuted
		if n.active {
			col = colText
		}
		paintText(c, n.title, specBody, col,
			walk.Rectangle{X: b.X + 16, Y: b.Y, Width: b.Width - 20, Height: b.Height},
			walk.TextSingleLine|walk.TextVCenter|walk.TextEndEllipsis)
		return nil
	})
	if err != nil {
		return nil, err
	}
	box.onClick = onPick
	n.box = box
	return n, nil
}

func (n *navItem) setActive(v bool) {
	if n == nil || n.box == nil || n.active == v {
		return
	}
	n.active = v
	n.box.Invalidate()
}

// ---------- buttons ----------
//
// style.css defines three: primary (orange, full width), ghost (transparent with
// a line border) and danger (dark red). The web buttons use a vertical gradient;
// GDI here paints a flat colour, which is the one visible approximation.

type flatButton struct {
	box     *customBox
	text    string
	primary bool
	kind    string // "", "ghost", "danger"
	height  int
	minW    int
}

func newFlatButton(parent walk.Container, text string, primary bool, minWidth int, onClick func()) (*flatButton, error) {
	b := &flatButton{text: text, primary: primary, height: 44, minW: minWidth}
	box, err := newSizedBox(parent, walk.Size{Height: 44}, primary, func(c *walk.Canvas, bb walk.Rectangle) error {
		switch {
		case b.kind == "ghost":
			paintBox(c, bb, 0, colBorder, 10)
			paintText(c, b.text, specBody, colMuted, bb,
				walk.TextSingleLine|walk.TextVCenter|walk.TextCenter|walk.TextEndEllipsis)
		case b.kind == "danger":
			paintBox(c, bb, colDanger, colDangerB, 10)
			paintText(c, b.text, specBody, colDangerT, bb,
				walk.TextSingleLine|walk.TextVCenter|walk.TextCenter|walk.TextEndEllipsis)
		default:
			paintBox(c, bb, colAccent, 0, 10)
			paintText(c, b.text, specBold, colOnOrange, bb,
				walk.TextSingleLine|walk.TextVCenter|walk.TextCenter|walk.TextEndEllipsis)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	box.onClick = onClick
	b.box = box
	b.resize()
	return b, nil
}

// resize makes the button exactly as wide as its label plus padding, and never
// narrower than the minimum it was created with.
func (b *flatButton) resize() {
	if b == nil || b.box == nil {
		return
	}
	spec := specBody
	if b.kind != "ghost" && b.kind != "danger" {
		spec = specBold
	}
	t := textSizeOf(spec, b.text)
	w := t.Width + 28
	if w < b.minW {
		w = b.minW
	}
	h := b.height
	if t.Height+12 > h {
		h = t.Height + 12
	}
	b.box.setIdeal(w, h)
}

func newGhostButton(parent walk.Container, text string, minWidth int, onClick func()) (*flatButton, error) {
	b, err := newFlatButton(parent, text, false, minWidth, onClick)
	if err != nil {
		return nil, err
	}
	b.kind = "ghost"
	b.height = 34
	b.resize()
	return b, nil
}

func newDangerButton(parent walk.Container, text string, minWidth int, onClick func()) (*flatButton, error) {
	b, err := newFlatButton(parent, text, false, minWidth, onClick)
	if err != nil {
		return nil, err
	}
	b.kind = "danger"
	b.height = 44
	b.resize()
	return b, nil
}

func (b *flatButton) SetText(s string) {
	if b == nil || b.box == nil || b.text == s {
		return
	}
	b.text = s
	b.resize()
	b.box.repaint()
}

func (b *flatButton) SetVisible(v bool) {
	if b != nil && b.box != nil {
		b.box.SetVisible(v)
	}
}

func (b *flatButton) SetEnabled(v bool) {
	if b != nil && b.box != nil {
		b.box.SetEnabled(v)
	}
}

// FixWidth pins a button to one width instead of letting its text decide.
func (b *flatButton) FixWidth(w int) {
	if b == nil || b.box == nil {
		return
	}
	b.minW = w
	b.box.setIdeal(w, b.height)
}

// ---------- logo ----------

//go:embed web/logo-64.png
var logoPNG []byte

// logoBitmap decodes the same logo the web interface shows in its header.
func logoBitmap() (*walk.Bitmap, error) {
	img, err := png.Decode(bytes.NewReader(logoPNG))
	if err != nil {
		return nil, err
	}
	return walk.NewBitmapFromImage(img)
}
