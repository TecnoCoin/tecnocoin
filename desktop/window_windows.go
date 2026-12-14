//go:build windows

package main

import (
	"fmt"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
	"github.com/lxn/win"
)

// Native Win32 interface: real controls, no browser engine anywhere.
//
// The window is built in stages with walk's plain constructors, so every
// widget reports its own error. A stage that fails is recorded and skipped;
// the rest of the window still appears, and the problems are shown in a red
// banner on top plus data\logs\startup.log. The backend does all the work;
// this file is presentation only.

type nativeUI struct {
	app     *App
	backend Backend
	lang    string

	mw *walk.MainWindow

	// header strip
	pillNode, pillPeers, pillTop, pillMining *statusPill
	reuseLbl                                 *walk.Label
	banner                                   *walk.Label

	// layout
	navItems []*navItem
	navSel   string
	pages    map[string]*walk.Composite
	pageHost walk.Container
	scroll   *walk.ScrollView
	langBtn  *flatButton
	dpi      int
	columns  []walk.Container

	// wallet page
	walletComp  *walk.Composite
	welcomeComp *walk.Composite
	balanceLbl  *walk.Label
	unlockedLbl *walk.Label
	lockedLbl   *walk.Label
	addrEdit    *walk.LineEdit
	scanLine    *walk.Label
	matchLbl    *walk.Label
	nopayLbl    *walk.Label
	openCombo   *walk.ComboBox
	warnNoPass  *walk.Label // shown when the open wallet's keys file has no password
	openPass    *walk.LineEdit
	newName     *walk.LineEdit
	newPass     *walk.LineEdit
	newPass2    *walk.LineEdit
	resName     *walk.LineEdit
	resPass     *walk.LineEdit
	resPass2    *walk.LineEdit
	resWords    *walk.TextEdit

	// send / receive pages
	sendAddr   *walk.LineEdit
	sendAmount *walk.LineEdit
	sendTo     string
	sendAmt    string
	recvAddr   *walk.LineEdit

	// mining page
	threads         *walk.NumberEdit
	mineSpeedLbl    *walk.Label
	mineBlockLbl    *walk.Label
	minePeersLbl    *walk.Label
	mineStateLbl    *walk.Label
	btnPoolStart    *flatButton
	btnPoolStop     *flatButton
	poolSpeedLbl    *walk.Label
	poolAcceptedLbl *walk.Label
	poolRejectedLbl *walk.Label
	poolStateLbl    *walk.Label

	// settings page
	dataLbl *walk.Label
	peerLbl *walk.Label
	binLbl  *walk.Label

	// activity log
	logBox       *walk.TextEdit
	logClear     *flatButton
	btnLogToggle *flatButton

	btnCopy, btnPass, btnRescan, btnReconnect, btnClose *flatButton
	btnOpen, btnCreate, btnRestore, btnSend             *flatButton
	btnStart, btnStop, btnQuit                          *flatButton
	btnUpdate                                           *flatButton
	updLbl                                              *walk.Label
	btnRecvCopy                                         *flatButton

	texts        []uiText
	problems     []string
	building     bool
	langChanging bool
	lastLogLen   int
	wallets      []string
	stop         chan struct{}
	refreshStart int64 // when the refresh in flight began, 0 when none is
	shown        int32
	lastDiag     string
	lastDiagAt   time.Time
}

// uiText remembers which translation key belongs to which label or button, so
// switching language only has to walk one slice.
type uiText struct {
	label  *walk.Label
	button *flatButton
	key    string
}

// ---------- small helpers ----------

// px converts a 96 dpi design unit into native pixels for this window.
func (ui *nativeUI) px(v int) int {
	if ui.dpi <= 0 {
		return v
	}
	return walk.IntFrom96DPI(v, ui.dpi)
}

func (ui *nativeUI) T(key string, vars map[string]string) string {
	dict := i18nDict[ui.lang]
	if dict == nil {
		dict = i18nDict["en"]
	}
	s, ok := dict[key]
	if !ok {
		if en := i18nDict["en"]; en != nil {
			s = en[key]
		}
	}
	if s == "" {
		s = key
	}
	for k, v := range vars {
		s = strings.ReplaceAll(s, "{"+k+"}", v)
	}
	return s
}

func (ui *nativeUI) errText(err error) string {
	code := errorCode(err)
	if code != "" {
		if s := ui.T("err."+code, nil); s != "err."+code {
			return s
		}
	}
	return err.Error()
}

func (ui *nativeUI) info(msg string) {
	walk.MsgBox(ui.mw, ui.T("app.title", nil), msg, walk.MsgBoxIconInformation)
}

func (ui *nativeUI) fail(err error) {
	if ui.mw == nil {
		fatalBox(ui.errText(err))
		return
	}
	walk.MsgBox(ui.mw, ui.T("app.title", nil), ui.errText(err), walk.MsgBoxIconError)
}

// note records a problem instead of dying: the window keeps building.
func (ui *nativeUI) note(stage string, err error) {
	line := stage + ": " + err.Error()
	ui.problems = append(ui.problems, line)
	slog.Stage("interface problem: %s", line)
	if ui.app != nil {
		ui.app.logf("interface problem: %s", line)
	}
}

// stage runs one part of the window build, catching panics and errors.
func (ui *nativeUI) stage(name string, f func() error) {
	defer func() {
		if r := recover(); r != nil {
			ui.note(name, fmt.Errorf("panic: %v", r))
		}
	}()
	if err := f(); err != nil {
		ui.note(name, err)
	}
}

// label creates a translated label and remembers its key.
func (ui *nativeUI) label(parent walk.Container, key string, f *walk.Font, col walk.Color) *walk.Label {
	if parent == nil {
		return nil
	}
	l, err := walk.NewLabel(parent)
	if err != nil {
		ui.note("label "+key, err)
		return nil
	}
	if err := l.SetText(ui.T(key, nil)); err != nil {
		ui.note("label "+key, err)
	}
	if f != nil {
		l.SetFont(f)
	}
	if col != 0 {
		l.SetTextColor(col)
	}
	ui.texts = append(ui.texts, uiText{label: l, key: key})
	return l
}

// plainLabel creates a label with fixed (non translated) text.
func (ui *nativeUI) plainLabel(parent walk.Container, text string, f *walk.Font, col walk.Color) *walk.Label {
	if parent == nil {
		return nil
	}
	l, err := walk.NewLabel(parent)
	if err != nil {
		ui.note("label", err)
		return nil
	}
	_ = l.SetText(text)
	if f != nil {
		l.SetFont(f)
	}
	if col != 0 {
		l.SetTextColor(col)
	}
	return l
}

func (ui *nativeUI) button(parent walk.Container, key string, primary bool, minWidth int, onClick func()) *flatButton {
	if parent == nil {
		return nil
	}
	b, err := newFlatButton(parent, ui.T(key, nil), primary, minWidth, onClick)
	if err != nil {
		ui.note("button "+key, err)
		return nil
	}
	ui.texts = append(ui.texts, uiText{button: b, key: key})
	return b
}

func (ui *nativeUI) edit(parent walk.Container, password, readOnly bool) *walk.LineEdit {
	if parent == nil {
		return nil
	}
	e, err := walk.NewLineEdit(parent)
	if err != nil {
		ui.note("text field", err)
		return nil
	}
	// A fixed height keeps the control's minimum equal to what it wants, so a
	// card is never compressed under its own content.
	_ = e.SetMinMaxSize(walk.Size{Height: ui.px(26)}, walk.Size{Height: ui.px(26)})
	if password {
		e.SetPasswordMode(true)
	}
	if readOnly {
		_ = e.SetReadOnly(true)
	}
	e.SetFont(fontBody)
	e.SetTextColor(colText)
	e.SetBackground(brush(colInput))
	return e
}

func (ui *nativeUI) row(parent walk.Container, spacing int) *walk.Composite {
	if parent == nil {
		return nil
	}
	c, err := walk.NewComposite(parent)
	if err != nil {
		ui.note("row", err)
		return nil
	}
	c.SetBackground(brush(colCard))
	lay := walk.NewHBoxLayout()
	_ = lay.SetMargins(walk.Margins{})
	lay.SetSpacing(spacing)
	_ = c.SetLayout(lay)
	return c
}

// card is a dark panel with a title line, holding one group of controls.
func (ui *nativeUI) card(parent walk.Container, titleKey string) *walk.Composite {
	if parent == nil {
		return nil
	}
	c, err := walk.NewComposite(parent)
	if err != nil {
		ui.note("card "+titleKey, err)
		return nil
	}
	c.SetBackground(brush(colPanel))
	lay := walk.NewVBoxLayout()
	_ = lay.SetMargins(walk.Margins{HNear: 16, HFar: 16, VNear: 14, VFar: 14})
	lay.SetSpacing(10)
	_ = c.SetLayout(lay)
	if titleKey != "" {
		ui.label(c, titleKey, fontBold, colAccent)
	}
	return c
}

// spacer pushes what follows to the right. walk's Spacer has no window and
// paints nothing, so it cannot leave a coloured bar behind the way a painted
// composite did.
func (ui *nativeUI) spacer(parent walk.Container) *walk.Spacer {
	if parent == nil {
		return nil
	}
	// Growable but not greedy: walk keeps greedy items out of their place in the
	// row, and this one has to stay between the things it separates.
	sp, err := walk.NewSpacerWithCfg(parent, &walk.SpacerCfg{
		LayoutFlags: walk.ShrinkableHorz | walk.GrowableHorz,
		SizeHint:    walk.Size{},
	})
	if err != nil {
		ui.note("spacer", err)
		return nil
	}
	return sp
}

// page creates one section of the right hand column.
func (ui *nativeUI) page(name string) *walk.Composite {
	if ui.pageHost == nil {
		return nil
	}
	c, err := walk.NewComposite(ui.pageHost)
	if err != nil {
		ui.note("page "+name, err)
		return nil
	}
	c.SetBackground(brush(colBg))
	lay := walk.NewVBoxLayout()
	_ = lay.SetMargins(walk.Margins{})
	lay.SetSpacing(12)
	_ = c.SetLayout(lay)
	if ui.pages == nil {
		ui.pages = make(map[string]*walk.Composite)
	}
	ui.pages[name] = c
	return c
}

// ---------- lifecycle ----------

func runNativeUI(app *App, backend Backend) {
	// Register the Win95 common controls (which include the tooltip class)
	// before walk builds anything. walk's own one-time init asks for the
	// link, listview, progress, tab and treeview classes only, and the
	// tooltip class is the one walk needs first: without it, a process that
	// did not get comctl32 6 through an application manifest fails while the
	// main window is being built. The application manifest is embedded now,
	// so this is the second line of defence.
	var icc win.INITCOMMONCONTROLSEX
	icc.DwSize = uint32(unsafe.Sizeof(icc))
	icc.DwICC = win.ICC_WIN95_CLASSES
	win.InitCommonControlsEx(&icc)

	initFonts()
	ui := &nativeUI{app: app, backend: backend, lang: "en", stop: make(chan struct{})}
	if !ui.build() {
		return
	}

	go func() {
		time.Sleep(20 * time.Second)
		if atomic.LoadInt32(&ui.shown) == 0 {
			slog.Stage("window did not appear within 20 seconds")
			fatalBox("TecnoCoin's window did not appear.\n\nThe startup details were written to:\n" + slog.Path())
		}
	}()
	go ui.heartbeat()

	go ui.pollLoop()
	slog.Stage("message loop entered")
	code := ui.mw.Run()
	slog.Stage("message loop exited with code %d", code)
	close(ui.stop)
}

// heartbeat proves the message loop is alive and reports what Windows thinks
// the window looks like. Three beats, then it stops.
func (ui *nativeUI) heartbeat() {
	prev := time.Duration(0)
	for _, d := range []time.Duration{10 * time.Second, 30 * time.Second, 60 * time.Second} {
		time.Sleep(d - prev)
		prev = d
		ui.logWindow("heartbeat at " + d.String())
	}
}

func (ui *nativeUI) logWindow(what string) {
	if ui.mw == nil {
		return
	}
	b := ui.mw.Bounds()
	slog.Stage("%s: handle=%#x visible=%v rect=(%d,%d %dx%d)", what, ui.mw.Handle(), ui.mw.Visible(), b.X, b.Y, b.Width, b.Height)
}

func (ui *nativeUI) pollLoop() {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ui.stop:
			return
		case <-t.C:
			ui.refreshAsync()
		}
	}
}

// build returns false only when not even the main window could be created.
func (ui *nativeUI) build() (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			slog.Crash(r, debug.Stack())
			ui.note("window", fmt.Errorf("panic: %v", r))
			ok = ui.mw != nil
		}
	}()

	mw, err := walk.NewMainWindow()
	if err != nil {
		slog.Stage("cannot create the main window: %v", err)
		fatalBox("TecnoCoin could not create its window: " + err.Error() + "\n\nDetails: " + slog.Path())
		return false
	}
	ui.mw = mw
	// Composite the frame and clip children: a child never paints over its
	// parent's background, so a repaint cannot flash the bar behind it.
	if style := win.GetWindowLongPtr(mw.Handle(), win.GWL_STYLE); style != 0 {
		win.SetWindowLongPtr(mw.Handle(), win.GWL_STYLE, style|win.WS_CLIPCHILDREN)
	}
	if ex := win.GetWindowLongPtr(mw.Handle(), win.GWL_EXSTYLE); ex != 0 {
		win.SetWindowLongPtr(mw.Handle(), win.GWL_EXSTYLE, ex|uintptr(win.WS_EX_COMPOSITED))
	}
	ui.dpi = int(win.GetDpiForWindow(mw.Handle()))
	if ui.dpi <= 0 {
		ui.dpi = 96
	}
	measureDPI = ui.dpi
	ui.building = true
	defer func() { ui.building = false }()
	mw.SetTitle("TecnoCoin")
	mw.SetBackground(brush(colBg))
	ui.fitWindow(mw)
	main := walk.NewVBoxLayout()
	_ = main.SetMargins(walk.Margins{})
	main.SetSpacing(0)
	if err := mw.SetLayout(main); err != nil {
		ui.note("window layout", err)
	}

	mw.SetSuspended(true)

	ui.stage("header", ui.buildHeader)
	ui.stage("body", ui.buildBody)

	mw.SetSuspended(false)

	ui.applyThreadRange()
	ui.relabel()
	ui.showSection("wallet")
	if len(ui.problems) > 0 {
		ui.showProblems()
	}
	slog.Stage("UI constructed with %d problem(s)", len(ui.problems))

	// walk's Run does not show the window by itself. The declarative builder
	// did it with a deferred Show at the end of Create, so an imperative build
	// must do the same or the process sits in its message loop invisible.
	mw.Show()
	// Open filling the screen, the way a desktop wallet should: the window is
	// resizable and the layout follows the real client size from there.
	win.ShowWindow(mw.Handle(), win.SW_MAXIMIZE)
	ui.logWindow("window shown")
	time.AfterFunc(1500*time.Millisecond, func() {
		if ui.mw == nil {
			return
		}
		ui.mw.Synchronize(ui.logLayout)
	})

	mw.Starting().Attach(func() {
		slog.Stage("starting event")
		ui.logWindow("starting")
		if ui.mw.Visible() {
			atomic.StoreInt32(&ui.shown, 1)
		} else {
			ui.note("window visible", fmt.Errorf("the window is still hidden after Show"))
		}
		if ui.backend != nil {
			go ui.backend.StartNode()
		}
		ui.refreshAsync()
	})
	return true
}

// logLayout writes the real geometry of the main parts of the window to the
// startup log. There is no Windows desktop to look at from here, so this is how
// a layout problem gets a number attached to it instead of a guess.
func (ui *nativeUI) logLayout() {
	defer func() {
		_ = recover()
	}()
	if ui.mw == nil {
		return
	}
	cb := ui.mw.ClientBounds()
	slog.Stage("layout: window client %dx%d, dpi %d", cb.Width, cb.Height, ui.dpi)
	where := func(name string, w walk.Widget) {
		if w == nil {
			return
		}
		b := w.BoundsPixels()
		slog.Stage("layout: %s at %d,%d %dx%d", name, b.X, b.Y, b.Width, b.Height)
	}
	if ui.scroll != nil {
		where("scroll view", ui.scroll)
	}
	if ui.welcomeComp != nil {
		where("welcome view", ui.welcomeComp)
	}
	if ui.pillNode != nil && ui.pillNode.box != nil {
		b := ui.pillNode.box.BoundsPixels()
		slog.Stage("layout: node pill at %d,%d %dx%d, wanted %dx%d", b.X, b.Y, b.Width, b.Height, ui.pillNode.box.ideal.Width, ui.pillNode.box.ideal.Height)
	}
	if ui.pillPeers != nil && ui.pillPeers.box != nil {
		where("peers pill", ui.pillPeers.box)
	}
	if ui.langBtn != nil && ui.langBtn.box != nil {
		where("language pill", ui.langBtn.box)
	}
	if ui.btnCreate != nil && ui.btnCreate.box != nil {
		b := ui.btnCreate.box.BoundsPixels()
		slog.Stage("layout: create button at %d,%d %dx%d, wanted %dx%d", b.X, b.Y, b.Width, b.Height, ui.btnCreate.box.ideal.Width, ui.btnCreate.box.ideal.Height)
	}
	if ui.newName != nil {
		where("wallet name field", ui.newName)
	}
	if ui.logBox != nil {
		where("activity log", ui.logBox)
	}

	// Write what these controls actually paint to PNG files next to the log.
	// There is no Windows screen here, so this is how the captions get checked
	// on the machine that has the real fonts.
	dir := filepath.Dir(slog.Path())
	dump := func(name string, box *customBox) {
		if box == nil {
			return
		}
		path := filepath.Join(dir, name+".png")
		if err := box.dumpPNG(path); err != nil {
			slog.Stage("ui dump %s: %v", name, err)
		} else {
			slog.Stage("ui dump %s written to %s", name, path)
		}
	}
	if ui.btnCreate != nil {
		dump("ui-create-button", ui.btnCreate.box)
	}
	if ui.btnRestore != nil {
		dump("ui-restore-button", ui.btnRestore.box)
	}
	if ui.pillNode != nil {
		dump("ui-node-pill", ui.pillNode.box)
	}
	if ui.pillPeers != nil {
		dump("ui-peers-pill", ui.pillPeers.box)
	}
	if ui.langBtn != nil {
		dump("ui-language-pill", ui.langBtn.box)
	}
}

// ---------- header ----------

func (ui *nativeUI) buildHeader() error {
	h, err := walk.NewComposite(ui.mw)
	if err != nil {
		return err
	}
	h.SetBackground(brush(colBg))
	lay := walk.NewHBoxLayout()
	_ = lay.SetMargins(walk.Margins{HNear: ui.px(26), HFar: ui.px(26), VNear: ui.px(12), VFar: ui.px(12)})
	lay.SetSpacing(ui.px(12))
	if err := h.SetLayout(lay); err != nil {
		return err
	}
	// A fixed band: the header never borrows height from the body.
	_ = h.SetMinMaxSize(walk.Size{Height: ui.px(86)}, walk.Size{Height: ui.px(86)})

	// brand: logo, name, tagline
	if iv, err := walk.NewImageView(h); err == nil {
		if bmp, err := logoBitmap(); err == nil {
			_ = iv.SetImage(bmp)
		} else {
			ui.note("logo", err)
		}
		_ = iv.SetMinMaxSize(walk.Size{Width: ui.px(56), Height: ui.px(56)}, walk.Size{Width: ui.px(56), Height: ui.px(56)})
	} else {
		ui.note("logo view", err)
	}

	bc, err := walk.NewComposite(h)
	if err != nil {
		return err
	}
	bc.SetBackground(brush(colBg))
	bl := walk.NewVBoxLayout()
	_ = bl.SetMargins(walk.Margins{})
	bl.SetSpacing(0)
	if err := bc.SetLayout(bl); err != nil {
		return err
	}
	ui.plainLabel(bc, "TecnoCoin", fontTitle, colText)
	ui.label(bc, "app.tag", fontSmall, colMuted)

	// everything after this is pushed to the right edge
	ui.spacer(h)

	if ui.pillNode, err = newStatusPill(h, ui.T("cap.node", nil), ui.px(200)); err != nil {
		return err
	}
	if ui.pillPeers, err = newStatusPill(h, ui.T("cap.peers", nil), ui.px(104)); err != nil {
		return err
	}
	if ui.pillMining, err = newStatusPill(h, ui.T("cap.mining", nil), ui.px(150)); err != nil {
		return err
	}
	ui.pillMining.SetVisible(false)

	// Shown only when the daemon we are talking to was not started by this app.
	ui.reuseLbl = ui.plainLabel(h, "", fontSmall, colAmber)
	if ui.reuseLbl != nil {
		ui.reuseLbl.SetVisible(false)
		_ = ui.reuseLbl.SetMinMaxSize(walk.Size{}, walk.Size{Width: ui.px(210)})
	}

	// language: a ghost pill that steps through the languages, so the header
	// holds no raw native combo box
	if b, err := newGhostButton(h, ui.langLabel(), 0, ui.cycleLanguage); err == nil {
		ui.langBtn = b
		_ = b.box.SetToolTipText("Language")
	} else {
		ui.note("language button", err)
	}

	ui.separator(ui.mw)
	return nil
}

// separator draws the 1px line the web layout uses between the top bar, the
// content and the footer.
func (ui *nativeUI) separator(parent walk.Container) {
	_, err := newSizedBox(parent, walk.Size{Height: 1}, true, func(c *walk.Canvas, b walk.Rectangle) error {
		if br := brush(colBorder); br != nil {
			_ = c.FillRectangle(br, walk.Rectangle{X: b.X, Y: b.Y, Width: b.Width, Height: 1})
		}
		return nil
	})
	if err != nil {
		ui.note("separator", err)
		return
	}
}

// fitWindow sizes the window to 980x700, centred on the work area, and shrinks
// it to fit a smaller screen instead of opening taller than the display.
func (ui *nativeUI) fitWindow(mw *walk.MainWindow) {
	const spiGetWorkArea = 0x0030

	var r win.RECT
	ok := win.SystemParametersInfo(spiGetWorkArea, 0, unsafe.Pointer(&r), 0)
	sw, sh := 1024, 768
	left, top := 0, 0
	if ok && r.Right > r.Left && r.Bottom > r.Top {
		sw = int(r.Right - r.Left)
		sh = int(r.Bottom - r.Top)
		left, top = int(r.Left), int(r.Top)
	} else if cx, cy := int(win.GetSystemMetrics(win.SM_CXSCREEN)), int(win.GetSystemMetrics(win.SM_CYSCREEN)); cx > 0 && cy > 0 {
		sw, sh = cx, cy
	}

	w, h := 980, 700
	if w > sw-24 {
		w = sw - 24
	}
	if h > sh-48 {
		h = sh - 48
	}
	if w < 520 {
		w = 520
	}
	if h < 420 {
		h = 420
	}

	minW, minH := 900, 620
	if minW > w {
		minW = w
	}
	if minH > h {
		minH = h
	}
	if err := mw.SetMinMaxSizePixels(walk.Size{Width: minW, Height: minH}, walk.Size{}); err != nil {
		ui.note("window size", err)
	}
	x := left + (sw-w)/2
	y := top + (sh-h)/2
	if err := mw.SetBoundsPixels(walk.Rectangle{X: x, Y: y, Width: w, Height: h}); err != nil {
		ui.note("window size", err)
	}
	slog.Stage("window sized to %dx%d at (%d,%d); work area %dx%d", w, h, x, y, sw, sh)
}

// ---------- body ----------

func (ui *nativeUI) buildBody() error {
	body, err := walk.NewComposite(ui.mw)
	if err != nil {
		return err
	}
	body.SetBackground(brush(colBg))
	lay := walk.NewVBoxLayout()
	_ = lay.SetMargins(walk.Margins{HNear: ui.px(26), HFar: ui.px(26), VNear: ui.px(6), VFar: 0})
	lay.SetSpacing(ui.px(10))
	if err := body.SetLayout(lay); err != nil {
		return err
	}

	// red banner for interface problems and missing binaries
	if ui.banner, err = walk.NewLabel(body); err != nil {
		return err
	}
	ui.banner.SetTextColor(colRed)
	ui.banner.SetFont(fontSmall)
	ui.banner.SetVisible(false)

	// the cards live inside a scroll view: if they are taller than the window,
	// this area scrolls and the window itself never grows past the screen
	sv, err := walk.NewScrollView(body)
	if err != nil {
		return err
	}
	ui.scroll = sv
	sv.SetBackground(brush(colBg))
	sl := walk.NewVBoxLayout()
	_ = sl.SetMargins(walk.Margins{})
	sl.SetSpacing(18)
	if err := sv.SetLayout(sl); err != nil {
		return err
	}
	ui.pageHost = sv

	ui.stage("views", ui.buildViews)
	ui.stage("activity log", func() error { return ui.buildLog(sv) })
	ui.separator(body)
	ui.stage("footer", func() error { return ui.buildFooter(body) })
	return nil
}

// buildFooter is the bottom strip from the web interface: one muted sentence on
// the left and a small ghost quit button on the right.
func (ui *nativeUI) buildFooter(parent walk.Container) error {
	f, err := walk.NewComposite(parent)
	if err != nil {
		return err
	}
	f.SetBackground(brush(colBg))
	lay := walk.NewHBoxLayout()
	_ = lay.SetMargins(walk.Margins{VNear: ui.px(10), VFar: ui.px(12)})
	lay.SetSpacing(ui.px(12))
	if err := f.SetLayout(lay); err != nil {
		return err
	}
	_ = f.SetMinMaxSize(walk.Size{Height: ui.px(46)}, walk.Size{Height: ui.px(46)})
	ui.label(f, "foot.note", fontSmall, colMuted)
	ui.spacer(f)
	ui.updLbl = ui.plainLabel(f, "", fontSmall, colMuted)
	if ui.updLbl != nil {
		_ = ui.updLbl.SetMinMaxSize(walk.Size{}, walk.Size{Width: ui.px(260)})
		setLabel(ui.updLbl, ui.T("upd.version", map[string]string{"v": appVersion}))
	}
	if b, err := newGhostButton(f, ui.T("upd.btn", nil), 0, ui.updateNow); err == nil {
		ui.btnUpdate = b
		ui.texts = append(ui.texts, uiText{button: b, key: "upd.btn"})
	} else {
		ui.note("update button", err)
	}
	btn, err := newGhostButton(f, ui.T("foot.quit", nil), 0, ui.quit)
	if err != nil {
		return err
	}
	ui.btnQuit = btn
	ui.texts = append(ui.texts, uiText{button: btn, key: "foot.quit"})
	return nil
}

// ---------- cards and columns ----------

// cardBox is one panel from the web layout. The web cards are rounded with a
// drop shadow; a walk composite paints a rectangle, so the rounding and the
// shadow are the two things this port cannot reproduce.
func (ui *nativeUI) cardBox(parent walk.Container) *walk.Composite {
	c, err := walk.NewComposite(parent)
	if err != nil {
		ui.note("card", err)
		return nil
	}
	c.SetBackground(brush(colCard))
	lay := walk.NewVBoxLayout()
	_ = lay.SetMargins(walk.Margins{HNear: 20, HFar: 20, VNear: 18, VFar: 20})
	lay.SetSpacing(6)
	if err := c.SetLayout(lay); err != nil {
		ui.note("card layout", err)
		return nil
	}
	return c
}

// cardHead is the row at the top of a card: its title on the left and small
// ghost buttons on the right.
func (ui *nativeUI) cardHead(card walk.Container, titleKey string, buttons ...*flatButton) {
	head := ui.row(card, 8)
	ui.label(head, titleKey, fontCard, colText)
	ui.spacer(head)
	for _, b := range buttons {
		if b != nil && b.box != nil {
			head.Children().Add(b.box)
		}
	}
}

// twoColumn builds the 1fr 1fr grid from the web layout and remembers both
// columns so they can be kept at equal width when the window is resized.
func (ui *nativeUI) twoColumn(parent walk.Container) (walk.Container, walk.Container, error) {
	row, err := walk.NewComposite(parent)
	if err != nil {
		return nil, nil, err
	}
	row.SetBackground(brush(colBg))
	lay := walk.NewHBoxLayout()
	_ = lay.SetMargins(walk.Margins{})
	lay.SetSpacing(18)
	if err := row.SetLayout(lay); err != nil {
		return nil, nil, err
	}
	left, err := walk.NewComposite(row)
	if err != nil {
		return nil, nil, err
	}
	left.SetBackground(brush(colBg))
	ll := walk.NewVBoxLayout()
	_ = ll.SetMargins(walk.Margins{})
	ll.SetSpacing(0)
	if err := left.SetLayout(ll); err != nil {
		return nil, nil, err
	}
	right, err := walk.NewComposite(row)
	if err != nil {
		return nil, nil, err
	}
	right.SetBackground(brush(colBg))
	rl := walk.NewVBoxLayout()
	_ = rl.SetMargins(walk.Margins{})
	rl.SetSpacing(0)
	if err := right.SetLayout(rl); err != nil {
		return nil, nil, err
	}
	// Both columns start at the same minimum width and are free to grow, so a
	// box layout splits the spare width equally between them.
	_ = left.SetMinMaxSize(walk.Size{Width: ui.px(300)}, walk.Size{})
	_ = right.SetMinMaxSize(walk.Size{Width: ui.px(300)}, walk.Size{})
	ui.columns = append(ui.columns, left, right)
	return left, right, nil
}

// ---------- views ----------

func (ui *nativeUI) buildViews() error {
	host := ui.pageHost
	if host == nil {
		return fmt.Errorf("no page host")
	}

	// welcome: create and open side by side, restore across both columns
	welcome, err := walk.NewComposite(host)
	if err != nil {
		return err
	}
	welcome.SetBackground(brush(colBg))
	wl := walk.NewVBoxLayout()
	_ = wl.SetMargins(walk.Margins{})
	wl.SetSpacing(18)
	if err := welcome.SetLayout(wl); err != nil {
		return err
	}
	ui.welcomeComp = welcome

	left, right, err := ui.twoColumn(welcome)
	if err != nil {
		return err
	}
	ui.buildCreateCard(left)
	ui.buildOpenCard(right)
	ui.buildRestoreCard(welcome)

	// wallet: the wallet card and the mining card side by side
	wv, err := walk.NewComposite(host)
	if err != nil {
		return err
	}
	wv.SetBackground(brush(colBg))
	vl := walk.NewVBoxLayout()
	_ = vl.SetMargins(walk.Margins{})
	vl.SetSpacing(18)
	if err := wv.SetLayout(vl); err != nil {
		return err
	}
	ui.walletComp = wv

	wleft, wright, err := ui.twoColumn(wv)
	if err != nil {
		return err
	}
	ui.buildWalletCard(wleft)
	ui.buildMiningCard(wright)

	// nothing is open yet: start on the welcome view, the state decides after
	wv.SetVisible(false)
	return nil
}

func (ui *nativeUI) buildCreateCard(parent walk.Container) {
	card := ui.cardBox(parent)
	if card == nil {
		return
	}
	ui.cardHead(card, "create.title")
	ui.label(card, "create.lead", fontSmall, colMuted)
	ui.label(card, "f.walletname", fontSmall, colMuted)
	ui.newName = ui.edit(card, false, false)
	ui.label(card, "f.password", fontSmall, colMuted)
	ui.newPass = ui.edit(card, true, false)
	ui.label(card, "f.password2", fontSmall, colMuted)
	ui.newPass2 = ui.edit(card, true, false)
	btn, err := newFlatButton(card, ui.T("create.btn", nil), true, 120, ui.createWallet)
	if err != nil {
		ui.note("create button", err)
	} else {
		ui.btnCreate = btn
		ui.texts = append(ui.texts, uiText{button: btn, key: "create.btn"})
	}
	ui.label(card, "create.warn", fontSmall, colAmber)
}

func (ui *nativeUI) buildOpenCard(parent walk.Container) {
	card := ui.cardBox(parent)
	if card == nil {
		return
	}
	ui.cardHead(card, "open.title")
	ui.label(card, "open.lead", fontSmall, colMuted)
	ui.label(card, "f.wallet", fontSmall, colMuted)
	combo, err := walk.NewComboBox(card)
	if err != nil {
		ui.note("wallet list", err)
	} else {
		ui.openCombo = combo
		combo.SetFont(fontBody)
		combo.SetBackground(brush(colInput))
		_ = combo.SetMinMaxSize(walk.Size{Height: ui.px(26)}, walk.Size{Height: ui.px(26)})
	}
	ui.label(card, "f.openpass", fontSmall, colMuted)
	ui.openPass = ui.edit(card, true, false)
	btn, err := newFlatButton(card, ui.T("open.btn", nil), true, 120, ui.openWallet)
	if err != nil {
		ui.note("open button", err)
	} else {
		ui.btnOpen = btn
		ui.texts = append(ui.texts, uiText{button: btn, key: "open.btn"})
	}
	ui.label(card, "open.none", fontSmall, colMuted)
}

func (ui *nativeUI) buildRestoreCard(parent walk.Container) {
	card := ui.cardBox(parent)
	if card == nil {
		return
	}
	ui.cardHead(card, "restore.title")
	ui.label(card, "restore.lead", fontSmall, colMuted)
	ui.label(card, "f.oldname", fontSmall, colMuted)
	ui.resName = ui.edit(card, false, false)
	ui.label(card, "f.newpassword", fontSmall, colMuted)
	ui.resPass = ui.edit(card, true, false)
	ui.label(card, "f.password2", fontSmall, colMuted)
	ui.resPass2 = ui.edit(card, true, false)
	ui.label(card, "f.words", fontSmall, colMuted)
	words, err := walk.NewTextEdit(card)
	if err != nil {
		ui.note("recovery words", err)
	} else {
		ui.resWords = words
		words.SetFont(fontMono)
		words.SetTextColor(colCode)
		words.SetBackground(brush(colInput))
		_ = words.SetMinMaxSize(walk.Size{Height: 64}, walk.Size{Height: 64})
	}
	btn, err := newFlatButton(card, ui.T("restore.btn", nil), true, 120, ui.restoreWallet)
	if err != nil {
		ui.note("restore button", err)
	} else {
		ui.btnRestore = btn
		ui.texts = append(ui.texts, uiText{button: btn, key: "restore.btn"})
	}
	ui.label(card, "restore.warn", fontSmall, colAmber)
}

// buildWalletCard is the wallet panel: the big balance, the spendable and locked
// lines, the address with Copy, the chain heights, the founder check and the
// actions, in the order the web card used.
func (ui *nativeUI) buildWalletCard(parent walk.Container) {
	card := ui.cardBox(parent)
	if card == nil {
		return
	}

	// header row: title, then the small ghost actions on the right
	head := ui.row(card, 8)
	ui.label(head, "wallet.title", fontCard, colText)
	ui.spacer(head)
	if b, err := newGhostButton(head, ui.T("wallet.changepass", nil), 150, ui.passDialog); err == nil {
		b.FixWidth(150)
		ui.btnPass = b
		ui.texts = append(ui.texts, uiText{button: b, key: "wallet.changepass"})
	} else {
		ui.note("change password button", err)
	}
	if b, err := newGhostButton(head, ui.T("wallet.close", nil), 90, ui.closeWallet); err == nil {
		b.FixWidth(90)
		ui.btnClose = b
		ui.texts = append(ui.texts, uiText{button: b, key: "wallet.close"})
	} else {
		ui.note("close button", err)
	}

	// the two chain tools sit on their own row under the title, same ghost style
	tools := ui.row(card, 8)
	ui.spacer(tools)
	if b, err := newGhostButton(tools, ui.T("wallet.rescan", nil), 100, ui.rescanWallet); err == nil {
		b.FixWidth(100)
		ui.btnRescan = b
		ui.texts = append(ui.texts, uiText{button: b, key: "wallet.rescan"})
	} else {
		ui.note("rescan button", err)
	}
	if b, err := newGhostButton(tools, ui.T("wallet.reconnect", nil), 120, ui.reconnectWallet); err == nil {
		b.FixWidth(120)
		ui.btnReconnect = b
		ui.texts = append(ui.texts, uiText{button: b, key: "wallet.reconnect"})
	} else {
		ui.note("reconnect button", err)
	}

	// the balance: 44px number with an orange TEC beside it
	brow := ui.row(card, 8)
	ui.balanceLbl = ui.plainLabel(brow, "0", fontBalance, colText)
	ui.plainLabel(brow, "TEC", fontCard, colAccent)
	ui.spacer(brow)

	ui.unlockedLbl = ui.plainLabel(card, "", fontSmall, colMuted)
	ui.lockedLbl = ui.plainLabel(card, "", fontSmall, colMuted)
	if ui.warnNoPass = ui.plainLabel(card, "", fontSmall, colAmber); ui.warnNoPass != nil {
		ui.warnNoPass.SetVisible(false)
	}

	ui.label(card, "wallet.addrlabel", fontSmall, colMuted)
	arow := ui.row(card, 8)
	if e := ui.edit(arow, false, true); e != nil {
		ui.addrEdit = e
		e.SetFont(fontMono)
		e.SetTextColor(colCode)
		_ = e.SetMinMaxSize(walk.Size{Height: 32}, walk.Size{Height: 32})
	}
	if b, err := newGhostButton(arow, ui.T("wallet.copy", nil), 80, ui.copyAddress); err == nil {
		b.FixWidth(80)
		ui.btnCopy = b
		ui.texts = append(ui.texts, uiText{button: b, key: "wallet.copy"})
	} else {
		ui.note("copy button", err)
	}

	// node height, wallet scan height, restore height
	ui.scanLine = ui.plainLabel(card, "", fontSmall, colMuted)
	// is this the founder wallet?
	ui.matchLbl = ui.plainLabel(card, "", fontSmall, colMuted)
	// plain words when the founder wallet sees no payment
	ui.nopayLbl = ui.plainLabel(card, "", fontSmall, colRed)
	if ui.nopayLbl != nil {
		ui.nopayLbl.SetVisible(false)
	}

	if b, err := newFlatButton(card, ui.T("wallet.send", nil), true, 120, ui.sendDialog); err == nil {
		ui.btnSend = b
		ui.texts = append(ui.texts, uiText{button: b, key: "wallet.send"})
	} else {
		ui.note("send button", err)
	}
}

// buildMiningCard is the mining panel: threads, start and stop, and the three
// statistic cells from the web layout.
func (ui *nativeUI) buildMiningCard(parent walk.Container) {
	card := ui.cardBox(parent)
	if card == nil {
		return
	}
	ui.cardHead(card, "mine.title")
	ui.label(card, "mine.lead", fontSmall, colMuted)

	trow := ui.row(card, 10)
	ui.label(trow, "mine.threads", fontSmall, colMuted)
	if threads, err := walk.NewNumberEdit(trow); err == nil {
		ui.threads = threads
		threads.SetFont(fontBody)
		threads.SetTextColor(colText)
		threads.SetBackground(brush(colInput))
		_ = threads.SetMinMaxSize(walk.Size{Width: 80, Height: 32}, walk.Size{Width: 80, Height: 32})
	} else {
		ui.note("threads", err)
	}
	ui.spacer(trow)

	brow := ui.row(card, 10)
	if b, err := newFlatButton(brow, ui.T("mine.start", nil), true, 150, ui.startMining); err == nil {
		ui.btnStart = b
		ui.texts = append(ui.texts, uiText{button: b, key: "mine.start"})
	} else {
		ui.note("start button", err)
	}
	if b, err := newDangerButton(brow, ui.T("mine.stop", nil), 130, ui.stopMining); err == nil {
		b.FixWidth(130)
		ui.btnStop = b
		ui.texts = append(ui.texts, uiText{button: b, key: "mine.stop"})
		b.SetVisible(false)
	} else {
		ui.note("stop button", err)
	}

	// three stat cells: speed, block, peers
	srow := ui.row(card, 10)
	ui.mineSpeedLbl = ui.statCell(srow, "mine.speed")
	ui.mineBlockLbl = ui.statCell(srow, "mine.block")
	ui.minePeersLbl = ui.statCell(srow, "mine.peers")
	ui.mineStateLbl = ui.plainLabel(card, "", fontSmall, colMuted)
	ui.label(card, "mine.note", fontSmall, colMuted)

	// Pool mining: the same coin, mined through the public pool with xmrig
	// instead of by the node. It pays the open wallet's address too.
	ui.label(card, "mine.pool.title", fontCard, colText)
	ui.label(card, "mine.pool.lead", fontSmall, colMuted)
	prow := ui.row(card, 10)
	if b, err := newFlatButton(prow, ui.T("mine.pool.start", nil), false, 190, ui.startPoolMining); err == nil {
		ui.btnPoolStart = b
		ui.texts = append(ui.texts, uiText{button: b, key: "mine.pool.start"})
	} else {
		ui.note("pool start button", err)
	}
	if b, err := newDangerButton(prow, ui.T("mine.pool.stop", nil), 170, ui.stopPoolMining); err == nil {
		b.FixWidth(170)
		ui.btnPoolStop = b
		ui.texts = append(ui.texts, uiText{button: b, key: "mine.pool.stop"})
		b.SetVisible(false)
	} else {
		ui.note("pool stop button", err)
	}
	psrow := ui.row(card, 10)
	ui.poolSpeedLbl = ui.statCell(psrow, "mine.pool.speed")
	ui.poolAcceptedLbl = ui.statCell(psrow, "mine.pool.accepted")
	ui.poolRejectedLbl = ui.statCell(psrow, "mine.pool.rejected")
	ui.poolStateLbl = ui.plainLabel(card, "", fontSmall, colMuted)
	ui.label(card, "mine.pool.first", fontSmall, colMuted)
	ui.label(card, "mine.pool.min", fontSmall, colMuted)
	ui.label(card, "mine.pool.close", fontSmall, colMuted)
	ui.label(card, "mine.pool.note", fontSmall, colMuted)
}

// statCell is one of the small boxes under the mining buttons: a muted caption
// and a bold value.
func (ui *nativeUI) statCell(parent walk.Container, key string) *walk.Label {
	cell, err := walk.NewComposite(parent)
	if err != nil {
		ui.note("stat cell", err)
		return nil
	}
	cell.SetBackground(brush(colInput))
	cl := walk.NewVBoxLayout()
	_ = cl.SetMargins(walk.Margins{HNear: 10, HFar: 10, VNear: 8, VFar: 8})
	cl.SetSpacing(2)
	if err := cell.SetLayout(cl); err != nil {
		ui.note("stat layout", err)
		return nil
	}
	ui.label(cell, key, fontSmall, colMuted)
	return ui.plainLabel(cell, dash, fontBold, colText)
}

// ---------- activity log ----------

func (ui *nativeUI) buildLog(parent walk.Container) error {
	card := ui.cardBox(parent)
	if card == nil {
		return fmt.Errorf("no card")
	}
	if err := card.SetMinMaxSize(walk.Size{Height: 200}, walk.Size{}); err != nil {
		ui.note("log panel size", err)
	}
	head := ui.row(card, 8)
	ui.label(head, "log.title", fontCard, colText)
	ui.spacer(head)
	if b, err := newGhostButton(head, ui.T("log.hide", nil), 90, ui.toggleLog); err == nil {
		b.FixWidth(90)
		ui.btnLogToggle = b
	} else {
		ui.note("log toggle", err)
	}
	if b, err := newGhostButton(head, ui.T("log.clear", nil), 100, ui.clearLog); err == nil {
		b.FixWidth(100)
		ui.logClear = b
		ui.texts = append(ui.texts, uiText{button: b, key: "log.clear"})
	} else {
		ui.note("clear log", err)
	}

	box, err := walk.NewTextEdit(card)
	if err != nil {
		return err
	}
	ui.logBox = box
	_ = box.SetReadOnly(true)
	box.SetFont(fontMono)
	box.SetTextColor(colLogText)
	box.SetBackground(brush(colInput))
	_ = box.SetMinMaxSize(walk.Size{Height: 130}, walk.Size{})
	return nil
}

// toggleLog shows and hides the log pane, like the Show/Hide button in the web
// interface.
func (ui *nativeUI) toggleLog() {
	if ui.logBox == nil {
		return
	}
	show := !ui.logBox.Visible()
	ui.logBox.SetVisible(show)
	if ui.btnLogToggle != nil {
		if show {
			ui.btnLogToggle.SetText(ui.T("log.hide", nil))
		} else {
			ui.btnLogToggle.SetText(ui.T("log.show", nil))
		}
	}
	if ui.scroll != nil {
		ui.scroll.RequestLayout()
	}
}

// ---------- send dialog ----------
//
// The web interface sends from a modal, so the native window does the same.
func (ui *nativeUI) sendDialog() {
	if ui.backend == nil {
		return
	}
	var dlg *walk.Dialog
	var addr, amount *walk.LineEdit
	var goBtn, cancel *walk.PushButton
	ui.sendAddr, ui.sendAmount = nil, nil
	ui.sendTo, ui.sendAmt = "", ""

	_, err := Dialog{
		AssignTo:      &dlg,
		Title:         ui.T("send.title", nil),
		Layout:        VBox{},
		MinSize:       Size{Width: 520, Height: 300},
		DefaultButton: &goBtn,
		CancelButton:  &cancel,
		Children: []Widget{
			Label{Text: ui.T("send.addr", nil)},
			LineEdit{AssignTo: &addr},
			Label{Text: ui.T("send.amount", nil)},
			LineEdit{AssignTo: &amount},
			Label{Text: ui.T("send.note", nil)},
			Composite{
				Layout: HBox{},
				Children: []Widget{
					PushButton{AssignTo: &goBtn, Text: ui.T("send.go", nil), OnClicked: func() {
						// read the fields while the dialog is still alive
						ui.sendTo = strings.TrimSpace(addr.Text())
						ui.sendAmt = strings.TrimSpace(amount.Text())
						dlg.Accept()
					}},
					PushButton{AssignTo: &cancel, Text: ui.T("send.cancel", nil), OnClicked: func() { dlg.Cancel() }},
				},
			},
		},
	}.Run(ui.mw)
	if err != nil {
		ui.fail(err)
		return
	}
	if ui.sendTo == "" && ui.sendAmt == "" {
		return
	}
	ui.sendNow()
}

// ---------- section switching ----------

// showSection keeps its name for the build sequence, but the web layout has no
// sidebar: the welcome and wallet views show themselves from the wallet state.
func (ui *nativeUI) showSection(name string) {
	ui.navSel = name
	if ui.scroll != nil {
		ui.scroll.RequestLayout()
	}
}

func (ui *nativeUI) applyThreadRange() {
	if ui.threads == nil {
		return
	}
	if err := ui.threads.SetRange(1, 255); err != nil {
		ui.note("threads range", err)
		return
	}
	cores := runtime.NumCPU() - 1
	if cores < 1 {
		cores = 1
	}
	if cores > 4 {
		cores = 4
	}
	if err := ui.threads.SetValue(float64(cores)); err != nil {
		ui.note("threads default", err)
	}
}

func (ui *nativeUI) showProblems() {
	msg := "Interface problems: " + strings.Join(ui.problems, " | ")
	slog.Stage("%s", msg)
	if ui.app != nil {
		ui.app.logf("%s", msg)
	}
	if ui.banner != nil {
		_ = ui.banner.SetText(msg)
		ui.banner.SetVisible(true)
	}
}

func (ui *nativeUI) quit() {
	if walk.MsgBox(ui.mw, ui.T("app.title", nil), ui.T("confirm.quit", nil), walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) == walk.DlgCmdYes {
		if ui.backend != nil {
			go ui.backend.Shutdown()
		}
		ui.mw.Close()
	}
}

// langLabel is the name of the current language, the way the web header shows
// it in its language control.
func (ui *nativeUI) langLabel() string {
	for _, l := range i18nLangs {
		if l.code == ui.lang {
			return l.label
		}
	}
	if len(i18nLangs) > 0 {
		return i18nLangs[0].label
	}
	return "English"
}

// cycleLanguage steps to the next language. The header control is a ghost pill
// painted by this program, so no native combo box appears in the window.
func (ui *nativeUI) cycleLanguage() {
	if ui.building || ui.langChanging {
		return
	}
	idx := 0
	for i, l := range i18nLangs {
		if l.code == ui.lang {
			idx = (i + 1) % len(i18nLangs)
			break
		}
	}
	ui.lang = i18nLangs[idx].code
	if ui.langBtn != nil {
		ui.langBtn.SetText(ui.langLabel())
	}
	ui.relabel()
	ui.refreshAsync()
}

// relabel sets every fixed text from the current language. Widgets whose
// stage failed are nil and are skipped.
func (ui *nativeUI) relabel() {
	if ui.mw == nil {
		return
	}
	ui.langChanging = true
	defer func() { ui.langChanging = false }()

	ui.mw.SetTitle(ui.T("app.title", nil))
	for _, t := range ui.texts {
		if t.label != nil {
			_ = t.label.SetText(ui.T(t.key, nil))
		}
		if t.button != nil {
			t.button.SetText(ui.T(t.key, nil))
		}
	}
	for _, n := range ui.navItems {
		if n.key != "" {
			n.title = ui.T(n.key, nil)
			if n.box != nil {
				n.box.Invalidate()
			}
		}
	}
	if ui.pillNode != nil {
		ui.pillNode.title = ui.T("cap.node", nil)
	}
	if ui.pillPeers != nil {
		ui.pillPeers.title = ui.T("cap.peers", nil)
	}
	if ui.pillTop != nil {
		ui.pillTop.title = ui.T("cap.top", nil)
	}
	// force the pills to repaint with the new captions
	if ui.pillNode != nil && ui.pillNode.box != nil {
		ui.pillNode.box.Invalidate()
	}
	if ui.pillPeers != nil && ui.pillPeers.box != nil {
		ui.pillPeers.box.Invalidate()
	}
	if ui.pillTop != nil && ui.pillTop.box != nil {
		ui.pillTop.box.Invalidate()
	}
	if ui.langBtn != nil {
		ui.langBtn.SetText(ui.langLabel())
	}
}

var dash = "-"

func itoa(v int64) string {
	if v < 0 {
		return dash
	}
	return strconv.FormatInt(v, 10)
}

// refreshWatchdog is how long a refresh may be in flight before the next tick
// starts a fresh one anyway. A normal refresh takes well under a second.
const refreshWatchdog = 12 * time.Second

// ---------- state refresh (never on the UI thread for the RPC part) ----------

func (ui *nativeUI) refreshAsync() {
	if ui.mw == nil {
		return
	}
	if ui.backend == nil {
		ui.mw.Synchronize(func() {
			if ui.banner != nil {
				_ = ui.banner.SetText(ui.T("banner.bin", nil))
				ui.banner.SetVisible(true)
			}
		})
		return
	}
	// One refresh at a time, but never latched: a local call that hangs used to
	// leave the flag set and every later tick returned here, which froze the
	// whole screen at the last state it had applied.
	now := time.Now()
	start := atomic.LoadInt64(&ui.refreshStart)
	if start != 0 {
		if age := now.Sub(time.Unix(0, start)); age < refreshWatchdog {
			return
		} else if ui.app != nil {
			ui.app.logf("the status refresh was stuck for %s, starting a fresh one", age.Round(time.Second))
		}
	}
	atomic.StoreInt64(&ui.refreshStart, now.UnixNano())
	go func() {
		defer atomic.StoreInt64(&ui.refreshStart, 0)
		st, err := ui.backend.State()
		ui.mw.Synchronize(func() { ui.applyState(st, err) })
	}()
}

// nodeStatus decides what the node is actually doing. monerod's "synchronized"
// only means "there is nothing to download", which is also true for a chain
// that has nothing but its genesis block, so it can never be used alone.
func (ui *nativeUI) nodeStatus(st State) (value string, dot walk.Color) {
	node := st.Node
	switch {
	case st.Error != "" && !st.Ready:
		return ui.T("v.down", nil), colRed
	case !node.Running:
		return ui.T("v.starting", nil), colAmber
	case !node.Syncing:
		// The daemon reports itself synchronized. That is the same flag it checks
		// before it will mine, so green here means Start mining can work.
		return ui.T("v.synced", map[string]string{"h": itoa(node.Height)}), colGreen
	case node.Peers == 0:
		return ui.T("v.nopeers", nil), colRed
	case node.Target > node.Height:
		return ui.T("v.syncing", map[string]string{"h": itoa(node.Height), "t": itoa(node.Target)}), colAmber
	case node.Busy:
		return ui.T("v.busy", map[string]string{"h": itoa(node.Height)}), colAmber
	default:
		return ui.T("v.waitpeer", map[string]string{"h": itoa(node.Height)}), colAmber
	}
}

func (ui *nativeUI) applyState(st State, err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.Crash(r, debug.Stack())
		}
	}()
	if ui.mw == nil || err != nil {
		return
	}

	node := st.Node
	value, dot := ui.nodeStatus(st)
	if ui.pillNode != nil {
		ui.pillNode.set(value, dot)
	}
	if ui.pillPeers != nil {
		pc := colMuted
		if node.Peers > 0 {
			pc = colGreen
		} else {
			pc = colRed
		}
		ui.pillPeers.set(itoa(int64(node.Peers)), pc)
	}
	if ui.reuseLbl != nil {
		if node.Reused {
			setLabel(ui.reuseLbl, ui.T("node.reused", nil))
			ui.reuseLbl.SetVisible(true)
		} else {
			ui.reuseLbl.SetVisible(false)
		}
	}
	if ui.pillMining != nil {
		if node.Mining {
			ui.pillMining.set(ui.T("v.mining", map[string]string{"r": node.Hashrate}), colGreen)
			ui.pillMining.SetVisible(true)
		} else {
			ui.pillMining.SetVisible(false)
		}
	}

	walletH := dash
	if st.Wallet.Open {
		walletH = itoa(st.Wallet.Height)
	}
	setLabel(ui.scanLine, ui.T("scan.line", map[string]string{
		"d": itoa(node.Height),
		"w": walletH,
		"r": itoa(st.Wallet.RestoreHeight),
	}))

	if ui.warnNoPass != nil {
		if st.Wallet.Open && st.Wallet.Unprotected {
			setLabel(ui.warnNoPass, ui.T("wallet.nopass", nil))
			ui.warnNoPass.SetVisible(true)
		} else {
			ui.warnNoPass.SetVisible(false)
		}
	}

	if ui.banner != nil && len(ui.problems) == 0 {
		if st.Error != "" && !st.Ready {
			_ = ui.banner.SetText(ui.T("banner.bin", nil))
			ui.banner.SetVisible(true)
		} else {
			ui.banner.SetVisible(false)
		}
	}

	// Switch views only when the wallet state actually changed: a relayout on
	// every refresh is what made the whole window redraw every few seconds.
	if ui.walletComp != nil && ui.walletComp.Visible() != st.Wallet.Open {
		ui.walletComp.SetVisible(st.Wallet.Open)
		if ui.welcomeComp != nil {
			ui.welcomeComp.SetVisible(!st.Wallet.Open)
		}
		if ui.pageHost != nil {
			ui.pageHost.RequestLayout()
		}
	}

	if st.Wallet.Open {
		setLabel(ui.balanceLbl, st.Wallet.Balance)
		setLabel(ui.unlockedLbl, ui.T("wallet.available", nil)+" "+st.Wallet.Unlocked+" TEC")
		setLabel(ui.lockedLbl, ui.T("wallet.locked", nil)+" "+st.Wallet.Locked+" TEC")
		setText(ui.addrEdit, st.Wallet.Address)
		if ui.matchLbl != nil {
			switch st.Wallet.FounderMatch {
			case "match":
				setLabel(ui.matchLbl, ui.T("wallet.founder.match", nil))
				ui.matchLbl.SetTextColor(colGreen)
			case "other":
				setLabel(ui.matchLbl, ui.T("wallet.founder.other", nil))
				ui.matchLbl.SetTextColor(colRed)
			default:
				setLabel(ui.matchLbl, "")
			}
		}
		if ui.nopayLbl != nil {
			if st.Wallet.FounderMatch == "match" && isZeroTEC(st.Wallet.Balance) {
				setLabel(ui.nopayLbl, ui.T("wallet.nopay", nil))
				ui.nopayLbl.SetVisible(true)
			} else {
				setLabel(ui.nopayLbl, "")
				ui.nopayLbl.SetVisible(false)
			}
		}
		setText(ui.recvAddr, st.Wallet.Address)
	} else if ui.openCombo != nil {
		if !sameStrings(ui.wallets, st.Wallet.Wallets) {
			ui.wallets = st.Wallet.Wallets
			list := st.Wallet.Wallets
			if list == nil {
				list = []string{}
			}
			if err := ui.openCombo.SetModel(list); err == nil && len(list) > 0 {
				_ = ui.openCombo.SetCurrentIndex(0)
			}
		}
	}

	if ui.btnStart != nil {
		ui.btnStart.SetVisible(!node.Mining)
		// Solo mining on a node that has not caught up throws the block away.
		// Keep the button shut until the daemon reports itself synchronized.
		canMine := node.Running && !node.Syncing
		ui.btnStart.SetEnabled(!node.Mining && canMine)
	}
	if ui.btnStop != nil {
		ui.btnStop.SetVisible(node.Mining)
	}
	if ui.mineBlockLbl != nil {
		setLabel(ui.mineBlockLbl, itoa(node.Height))
	}
	if ui.minePeersLbl != nil {
		setLabel(ui.minePeersLbl, itoa(int64(node.Peers)))
	}
	if ui.mineSpeedLbl != nil {
		speed := dash
		if node.Mining && node.Hashrate != "" {
			speed = node.Hashrate
		}
		setLabel(ui.mineSpeedLbl, speed)
	}
	if ui.mineStateLbl != nil {
		switch {
		case node.Mining:
			setLabel(ui.mineStateLbl, ui.T("pill.mining", map[string]string{"r": node.Hashrate}))
		case !node.Running || node.Syncing:
			setLabel(ui.mineStateLbl, ui.T("mine.syncwait", map[string]string{"h": itoa(node.Height), "t": itoa(node.Target)}))
		default:
			setLabel(ui.mineStateLbl, "")
		}
	}
	if ui.threads != nil && node.Mining && node.Threads > 0 {
		_ = ui.threads.SetValue(float64(node.Threads))
	}

	// pool mining
	pool := st.Pool
	if ui.btnPoolStart != nil {
		ui.btnPoolStart.SetVisible(!pool.Running)
	}
	if ui.btnPoolStop != nil {
		ui.btnPoolStop.SetVisible(pool.Running)
	}
	if ui.poolSpeedLbl != nil {
		v := dash
		if pool.Running && pool.Hashrate != "" {
			v = pool.Hashrate
		}
		setLabel(ui.poolSpeedLbl, v)
	}
	if ui.poolAcceptedLbl != nil {
		v := dash
		if pool.Running {
			v = fmt.Sprintf("%d", pool.Accepted)
		}
		setLabel(ui.poolAcceptedLbl, v)
	}
	if ui.poolRejectedLbl != nil {
		v := dash
		if pool.Running {
			v = fmt.Sprintf("%d", pool.Rejected)
		}
		setLabel(ui.poolRejectedLbl, v)
	}
	if ui.poolStateLbl != nil {
		switch {
		case !pool.Available:
			setLabel(ui.poolStateLbl, ui.T("err.nopoolminer", nil))
		case pool.LastError != "":
			setLabel(ui.poolStateLbl, pool.LastError)
		case pool.Running:
			setLabel(ui.poolStateLbl, ui.T("pill.mining", map[string]string{"r": pool.Hashrate})+" · "+pool.Uptime)
		default:
			setLabel(ui.poolStateLbl, "")
		}
	}

	// the Update button in the footer
	upd := st.Update
	if ui.updLbl != nil {
		switch upd.Status {
		case "checking":
			setLabel(ui.updLbl, ui.T("upd.checking", nil))
		case "latest":
			setLabel(ui.updLbl, ui.T("upd.latest", map[string]string{"v": upd.Current}))
		case "downloading":
			setLabel(ui.updLbl, ui.T("upd.downloading", map[string]string{"v": upd.Version}))
		case "installing":
			setLabel(ui.updLbl, ui.T("upd.installing", map[string]string{"v": upd.Version}))
		case "restarting":
			setLabel(ui.updLbl, ui.T("upd.restarting", nil))
		case "failed":
			setLabel(ui.updLbl, ui.T("upd.failed", map[string]string{"e": upd.Error}))
		default:
			setLabel(ui.updLbl, ui.T("upd.version", map[string]string{"v": upd.Current}))
		}
	}
	if ui.btnUpdate != nil {
		ui.btnUpdate.SetVisible(!upd.Busy)
	}

	if ui.dataLbl != nil {
		setLabel(ui.dataLbl, st.Data)
	}
	if ui.peerLbl != nil {
		setLabel(ui.peerLbl, st.Peer)
	}
	if ui.binLbl != nil {
		if st.Ready {
			setLabel(ui.binLbl, "tecnocoind, tecnocoin-wallet-rpc")
		} else {
			setLabel(ui.binLbl, dash)
		}
	}

	ui.logNodeDiagnostics(st)

	if ui.logBox != nil && len(st.Log) != ui.lastLogLen {
		ui.lastLogLen = len(st.Log)
		_ = ui.logBox.SetText(strings.Join(st.Log, "\r\n"))
	}
}

// logNodeDiagnostics writes the node's own view of the chain into the activity
// log when it changes, and once a minute otherwise, so the values are always
// there without flooding the log every two seconds.
func (ui *nativeUI) logNodeDiagnostics(st State) {
	if ui.app == nil {
		return
	}
	node := st.Node
	line := fmt.Sprintf("node: height=%d target=%d busy=%v nettype=%s top=%s peers=%d synced_flag=%v",
		node.Height, node.Target, node.Busy, node.Nettype, shortHash(node.TopHash), node.Peers, !node.Syncing)
	if line == ui.lastDiag && time.Since(ui.lastDiagAt) < time.Minute {
		return
	}
	if line == ui.lastDiag {
		return
	}
	ui.lastDiag = line
	ui.lastDiagAt = time.Now()
	ui.app.logf("%s", line)
}

// isZeroTEC reports whether a formatted balance is zero, however it is written.
func isZeroTEC(s string) bool {
	return strings.Trim(strings.TrimSpace(s), "0.") == ""
}

func shortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

func setLabel(l *walk.Label, s string) {
	if l != nil && l.Text() != s {
		_ = l.SetText(s)
	}
}

func setText(e *walk.LineEdit, s string) {
	if e != nil && e.Text() != s {
		_ = e.SetText(s)
	}
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ---------- actions ----------

// act runs a backend call off the UI thread and reports the outcome back on it.
func (ui *nativeUI) act(work func() error, done func(err error)) {
	if ui.backend == nil || ui.mw == nil {
		return
	}
	go func() {
		defer func() {
			if r := recover(); r != nil {
				slog.Crash(r, debug.Stack())
			}
		}()
		err := work()
		ui.mw.Synchronize(func() {
			done(err)
			ui.refreshAsync()
		})
	}()
}

func (ui *nativeUI) copyAddress() {
	addr := ""
	if ui.addrEdit != nil {
		addr = ui.addrEdit.Text()
	}
	if addr == "" {
		ui.fail(uiErr("nowallet", "nowallet"))
		return
	}
	if err := walk.Clipboard().SetText(addr); err != nil {
		ui.fail(uiErr("copyfail", "copy"))
		return
	}
	ui.info(ui.T("t.copied", nil))
}

func (ui *nativeUI) rescanWallet() {
	ui.act(
		func() error { return ui.backend.RescanBlockchain() },
		func(err error) {
			if err != nil {
				ui.fail(err)
			} else {
				ui.info(ui.T("t.rescanok", nil))
			}
		},
	)
}

func (ui *nativeUI) reconnectWallet() {
	ui.act(
		func() error { return ui.backend.ReconnectDaemon() },
		func(err error) {
			if err != nil {
				ui.fail(err)
			} else {
				ui.info(ui.T("t.reconnectok", nil))
			}
		},
	)
}

func (ui *nativeUI) closeWallet() {
	ui.act(
		func() error { return ui.backend.CloseWallet() },
		func(err error) {
			if err != nil {
				ui.fail(err)
			}
		},
	)
}

func (ui *nativeUI) startMining() {
	threads := 1
	if ui.threads != nil {
		threads = int(ui.threads.Value())
	}
	if threads < 1 {
		threads = 1
	}
	ui.act(
		func() error { return ui.backend.StartMining(threads) },
		func(err error) {
			if err != nil {
				ui.fail(err)
			} else {
				ui.info(ui.T("t.mine_on", map[string]string{"n": strconv.Itoa(threads)}))
			}
		},
	)
}

func (ui *nativeUI) stopMining() {
	ui.act(
		func() error { return ui.backend.StopMining() },
		func(err error) {
			if err != nil {
				ui.fail(err)
			} else {
				ui.info(ui.T("t.mine_off", nil))
			}
		},
	)
}

func (ui *nativeUI) startPoolMining() {
	threads := 1
	if ui.threads != nil {
		threads = int(ui.threads.Value())
	}
	if threads < 1 {
		threads = 1
	}
	ui.act(
		func() error { return ui.backend.StartPoolMining(threads) },
		func(err error) {
			if err != nil {
				ui.fail(err)
			} else {
				ui.info(ui.T("t.pool_on", map[string]string{"n": strconv.Itoa(threads)}))
			}
		},
	)
}

func (ui *nativeUI) stopPoolMining() {
	ui.act(
		func() error { return ui.backend.StopPoolMining() },
		func(err error) {
			if err != nil {
				ui.fail(err)
			} else {
				ui.info(ui.T("t.pool_off", nil))
			}
		},
	)
}

// updateNow is the Update button: check the site, verify, install and restart.
// It runs off the UI thread because it waits on the network.
func (ui *nativeUI) updateNow() {
	if ui.app == nil {
		return
	}
	go func() {
		if err := ui.app.UpdateNow(); err != nil {
			ui.app.logf("update: %v", err)
		}
	}()
}

func (ui *nativeUI) clearLog() {
	if ui.app != nil {
		ui.app.clearLog()
	}
	ui.lastLogLen = 0
	if ui.logBox != nil {
		_ = ui.logBox.SetText("")
	}
}

func (ui *nativeUI) createWallet() {
	if ui.newName == nil || ui.newPass == nil || ui.newPass2 == nil {
		ui.fail(uiErr("badrequest", "the wallet form is not available"))
		return
	}
	name := strings.TrimSpace(ui.newName.Text())
	p1, p2 := ui.newPass.Text(), ui.newPass2.Text()
	if name == "" {
		ui.fail(uiErr("name", "name"))
		return
	}
	if len(p1) < 8 {
		ui.fail(uiErr("short", "short"))
		return
	}
	if p1 != p2 {
		ui.fail(uiErr("badrequest", "mismatch"))
		return
	}
	ui.act(
		func() error {
			seed, err := ui.backend.CreateWallet(name, p1)
			if err != nil {
				return err
			}
			ui.mw.Synchronize(func() { ui.seedDialog(seed) })
			return nil
		},
		func(err error) {
			if err != nil {
				ui.fail(err)
			} else {
				ui.newPass.SetText("")
				ui.newPass2.SetText("")
			}
		},
	)
}

func (ui *nativeUI) openWallet() {
	if ui.openCombo == nil || ui.openPass == nil {
		ui.fail(uiErr("badrequest", "the wallet form is not available"))
		return
	}
	name := ui.openCombo.Text()
	pass := ui.openPass.Text()
	if name == "" || pass == "" {
		ui.fail(uiErr("nowallet", "pick"))
		return
	}
	ui.act(
		func() error { return ui.backend.OpenWallet(name, pass) },
		func(err error) {
			if err != nil {
				ui.fail(err)
				// A wallet from another chain can never open here. Offer the one
				// action that does work, instead of leaving him guessing.
				if errorCode(err) == "chain" &&
					walk.MsgBox(ui.mw, ui.T("app.title", nil), ui.T("t.restore_ask", nil), walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) == walk.DlgCmdYes {
					ui.showSection("wallet")
					if ui.resName != nil {
						_ = ui.resName.SetText(name)
					}
					if ui.resWords != nil {
						ui.resWords.SetFocus()
					}
				}
			} else {
				ui.openPass.SetText("")
				if ui.backend.WalletHasNoPassword() {
					ui.info(ui.T("t.nopass", nil))
				}
			}
		},
	)
}

func (ui *nativeUI) restoreWallet() {
	if ui.resName == nil || ui.resPass == nil || ui.resPass2 == nil || ui.resWords == nil {
		ui.fail(uiErr("badrequest", "the restore form is not available"))
		return
	}
	name := strings.TrimSpace(ui.resName.Text())
	p1, p2 := ui.resPass.Text(), ui.resPass2.Text()
	words := strings.Join(strings.Fields(ui.resWords.Text()), " ")
	if name == "" {
		ui.fail(uiErr("name", "name"))
		return
	}
	if len(p1) < 8 {
		ui.fail(uiErr("short", "short"))
		return
	}
	if p1 != p2 {
		ui.fail(uiErr("badrequest", "mismatch"))
		return
	}
	if len(strings.Fields(words)) != 25 {
		ui.fail(uiErr("seedwords", "25"))
		return
	}
	if file := ui.backend.WalletFile(); file != "" {
		if walk.MsgBox(ui.mw, ui.T("app.title", nil), ui.T("restore.closes", map[string]string{"file": file}), walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) != walk.DlgCmdYes {
			return
		}
	}
	ui.act(
		func() error { return ui.backend.RestoreWallet(name, p1, words) },
		func(err error) {
			if err != nil {
				ui.fail(err)
			} else {
				ui.resPass.SetText("")
				ui.resPass2.SetText("")
				ui.resWords.SetText("")
				ui.info(ui.T("t.restored", nil))
			}
		},
	)
}

func (ui *nativeUI) sendNow() {
	to, amt := ui.sendTo, ui.sendAmt
	if to == "" && ui.sendAddr != nil && ui.sendAmount != nil {
		to = strings.TrimSpace(ui.sendAddr.Text())
		amt = strings.TrimSpace(ui.sendAmount.Text())
	}
	if to == "" || amt == "" {
		ui.fail(uiErr("badrequest", "addramt"))
		return
	}
	ui.act(
		func() error {
			txid, _, err := ui.backend.Send(to, amt)
			if err != nil {
				return err
			}
			short := txid
			if len(short) > 16 {
				short = short[:16]
			}
			ui.mw.Synchronize(func() { ui.info(ui.T("t.sent", map[string]string{"id": short})) })
			return nil
		},
		func(err error) {
			if err != nil {
				ui.fail(err)
			} else {
				ui.sendTo, ui.sendAmt = "", ""
			}
		},
	)
}

// ---------- dialogs ----------

func (ui *nativeUI) seedDialog(seed string) {
	var dlg *walk.Dialog
	var words *walk.TextEdit
	var accept *walk.PushButton
	_, err := Dialog{
		AssignTo: &dlg,
		Title:    ui.T("seed.title", nil),
		Layout:   VBox{},
		MinSize:  Size{Width: 460, Height: 320},
		Children: []Widget{
			Label{Text: ui.T("seed.body", nil)},
			TextEdit{AssignTo: &words, ReadOnly: true, VScroll: true, MinSize: Size{Height: 120}, Text: seed},
			Label{Text: ui.T("seed.ack", nil)},
			PushButton{AssignTo: &accept, Text: ui.T("seed.done", nil), OnClicked: func() { dlg.Accept() }},
		},
	}.Run(ui.mw)
	if err != nil {
		ui.fail(err)
	}
}

func (ui *nativeUI) passDialog() {
	var dlg *walk.Dialog
	var oldp, newp, newp2 *walk.LineEdit
	var accept, cancel *walk.PushButton
	res, err := Dialog{
		AssignTo:      &dlg,
		Title:         ui.T("pass.title", nil),
		Layout:        Grid{Columns: 2, Spacing: 8},
		MinSize:       Size{Width: 420, Height: 200},
		DefaultButton: &accept,
		CancelButton:  &cancel,
		Children: []Widget{
			Label{Text: ui.T("pass.old", nil)}, LineEdit{AssignTo: &oldp, PasswordMode: true},
			Label{Text: ui.T("f.newpassword", nil)}, LineEdit{AssignTo: &newp, PasswordMode: true},
			Label{Text: ui.T("f.password2", nil)}, LineEdit{AssignTo: &newp2, PasswordMode: true},
			PushButton{AssignTo: &accept, Text: ui.T("pass.go", nil), OnClicked: func() { dlg.Accept() }},
			PushButton{AssignTo: &cancel, Text: ui.T("send.cancel", nil), OnClicked: func() { dlg.Cancel() }},
		},
	}.Run(ui.mw)
	if err != nil {
		ui.fail(err)
		return
	}
	if res != walk.DlgCmdOK {
		return
	}
	if newp.Text() != newp2.Text() {
		ui.fail(uiErr("badrequest", "mismatch"))
		return
	}
	ui.act(
		func() error { return ui.backend.ChangeWalletPassword(oldp.Text(), newp.Text()) },
		func(err error) {
			if err != nil {
				ui.fail(err)
			} else {
				ui.info(ui.T("t.passok", nil))
			}
		},
	)
}
