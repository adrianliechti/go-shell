//go:build windows

package shell

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The tray is an icon in the notification area and a popover: a borderless
// web view window that opens next to the icon, loaded once at startup and
// hidden while closed. Like a menu it takes its page's height, up to
// Tray.Height.

var (
	shell32                    = syscall.NewLazyDLL("shell32.dll")
	procShellNotifyIcon        = shell32.NewProc("Shell_NotifyIconW")
	procShellNotifyIconGetRect = shell32.NewProc("Shell_NotifyIconGetRect")
	shcore                     = syscall.NewLazyDLL("shcore.dll")
	procGetDpiForMonitor       = shcore.NewProc("GetDpiForMonitor")
	procCreateIconIndirect     = user32.NewProc("CreateIconIndirect")
	procDestroyIcon            = user32.NewProc("DestroyIcon")
	procCreateDIBSection       = gdi32.NewProc("CreateDIBSection")
	procCreateBitmap           = gdi32.NewProc("CreateBitmap")
)

const (
	nimAdd        = 0
	nimModify     = 1
	nimDelete     = 2
	nimSetVersion = 4

	nifMessage  = 0x01
	nifIcon     = 0x02
	nifTip      = 0x04
	nifShowTip  = 0x80
	iconVersion = 4 // NOTIFYICON_VERSION_4

	ninSelect    = 0x0400
	ninKeySelect = 0x0401

	trayIconID = 1

	smCxSmIcon = 49

	gwlStyle   = ^uintptr(15) // -16
	gwlExStyle = ^uintptr(19) // -20

	wsThickFrame   = 0x00040000
	wsClipChildren = 0x02000000

	swpShowWindow = 0x0040
	hwndTopmost   = ^uintptr(0) // -1

	dwmwaWindowCornerPreference = 33
	dwmwcpRound                 = 2

	// popoverGap separates the popover from the taskbar and the screen edge,
	// in logical pixels, as Windows 11's own flyouts are.
	popoverGap = 12

	// popoverSettle is how long after the popover opened or closed another
	// toggle is ignored. Clicking the icon while the popover is open first
	// deactivates it, which hides it, and the click arriving after that must
	// not open it again; the keyboard can also report one selection twice.
	popoverSettle = 300 * time.Millisecond
)

// trayScript is the popover page's side of the tray, as on macOS: it reports
// the height of the root element's box, the page's content height, whenever it
// changes, and asks to close the popover on an Escape the page left unhandled.
// It posts with go-webview2's Bind protocol directly, which works before the
// bound function's wrapper is installed.
const trayScript = `(() => {
 if (window !== window.top) return;
 const post = (m) => {
  const id = -2;
  const rpc = window._rpc = window._rpc || {nextSeq: 1};
  rpc[id] = {resolve: () => {}, reject: () => {}};
  window.chrome.webview.postMessage(JSON.stringify({id: id, method: '__shellTray', params: [m]}));
 };
 let last = 0;
 const report = () => {
  const h = Math.ceil(document.documentElement.getBoundingClientRect().height);
  if (h > 0 && h !== last) {
   last = h;
   post(h);
  }
 };
 const observe = () => new ResizeObserver(report).observe(document.documentElement);
 if (document.documentElement) observe();
 else document.addEventListener('readystatechange', observe, {once: true});
 window.addEventListener('keydown', (e) => {
  if (e.key === 'Escape') setTimeout(() => {
   if (!e.defaultPrevented) post('close');
  });
 });
})();`

type notifyIconData struct {
	CbSize          uint32
	Wnd             uintptr
	ID              uint32
	Flags           uint32
	CallbackMessage uint32
	Icon            uintptr
	Tip             [128]uint16
	State           uint32
	StateMask       uint32
	Info            [256]uint16
	Version         uint32 // union with uTimeout
	InfoTitle       [64]uint16
	InfoFlags       uint32
	GUIDItem        [16]byte
	BalloonIcon     uintptr
}

type notifyIconIdentifier struct {
	CbSize   uint32
	Wnd      uintptr
	ID       uint32
	GUIDItem [16]byte
}

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type iconInfo struct {
	Icon     int32
	XHotspot uint32
	YHotspot uint32
	Mask     uintptr
	Color    uintptr
}

type trayIcon struct {
	app            *winApp
	png            []byte
	tip            string
	icon           uintptr
	taskbarCreated uint32
	added          bool
}

// startTray creates the popover and adds the icon.
func (a *winApp) startTray() error {
	tray := a.opts.Tray

	if _, err := png.Decode(bytes.NewReader(tray.Icon)); err != nil {
		return fmt.Errorf("shell: Tray.Icon: %w", err)
	}

	if err := a.openPopoverUnlessClickHandled(tray); err != nil {
		return err
	}

	a.trayMenu = append([]MenuItem(nil), tray.Menu...)

	tip := tray.Tooltip
	if tip == "" {
		tip = a.opts.Title
	}

	name, _ := windows.UTF16PtrFromString("TaskbarCreated")
	taskbarCreated, _, _ := procRegisterWindowMsg.Call(uintptr(unsafe.Pointer(name)))

	a.tray = &trayIcon{app: a, png: tray.Icon, tip: tip, taskbarCreated: uint32(taskbarCreated)}

	// Before Explorer is up (an app started at sign-in) adding fails; the
	// TaskbarCreated broadcast adds the icon once the taskbar exists.
	a.tray.add()
	return nil
}

func (t *trayIcon) data() notifyIconData {
	d := notifyIconData{
		Wnd:             t.app.hwnd,
		ID:              trayIconID,
		Flags:           nifMessage | nifIcon | nifTip | nifShowTip,
		CallbackMessage: wmTrayCallback,
		Icon:            t.icon,
	}
	d.CbSize = uint32(unsafe.Sizeof(d))

	tip, _ := windows.UTF16FromString(t.tip)
	copy(d.Tip[:len(d.Tip)-1], tip)
	return d
}

// add creates the icon at the notification area's current size and adds it.
func (t *trayIcon) add() {
	t.recreateIcon()

	d := t.data()
	if ok, _, _ := procShellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&d))); ok == 0 {
		// Still there from before the taskbar announced itself again.
		if ok, _, _ := procShellNotifyIcon.Call(nimModify, uintptr(unsafe.Pointer(&d))); ok == 0 {
			t.added = false
			return
		}
	}

	d.Version = iconVersion
	procShellNotifyIcon.Call(nimSetVersion, uintptr(unsafe.Pointer(&d)))
	t.added = true
}

// refresh redraws the icon at the current size, after a display change.
func (t *trayIcon) refresh() {
	if !t.added {
		return
	}

	t.recreateIcon()

	d := t.data()
	procShellNotifyIcon.Call(nimModify, uintptr(unsafe.Pointer(&d)))
}

func (t *trayIcon) recreateIcon() {
	dpi, _, _ := procGetDpiForSystem.Call()
	if dpi == 0 {
		dpi = 96
	}

	size, _, _ := procGetSystemMetricsDPI.Call(smCxSmIcon, dpi)
	if size == 0 {
		size = 16
	}

	icon, err := iconFromPNG(t.png, int(size), lightTaskbar())
	if err != nil {
		return
	}

	if t.icon != 0 {
		procDestroyIcon.Call(t.icon)
	}

	t.icon = icon
}

func (t *trayIcon) remove() {
	if t.added {
		d := t.data()
		procShellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&d)))
		t.added = false
	}

	if t.icon != 0 {
		procDestroyIcon.Call(t.icon)
		t.icon = 0
	}
}

// event handles the icon's callback message (NOTIFYICON_VERSION_4: the event
// in the low word of lParam). A left click and the keyboard do what the tray
// was set up to do on a click; a right click opens the menu when there is one
// and otherwise does the same.
func (t *trayIcon) event(wp, lp uintptr) {
	switch lp & 0xFFFF {
	case wmContextMenu:
		if len(t.app.trayMenu) > 0 {
			t.app.showTrayMenu()
			return
		}

		t.app.trayClick()

	case ninSelect, ninKeySelect:
		t.app.trayClick()
	}
}

// openPopoverUnlessClickHandled creates the popover, which a tray with its own
// OnClick has no use for.
func (a *winApp) openPopoverUnlessClickHandled(tray *TrayOptions) error {
	if tray.OnClick != nil {
		return nil
	}

	return a.openPopover()
}

// trayClick runs the app's click handler, or toggles the popover.
func (a *winApp) trayClick() {
	if f := a.opts.Tray.OnClick; f != nil {
		a.trayEvents.post(f)
		return
	}

	a.togglePopover()
}

// showTrayMenu tracks the tray menu, owned by the app window, and hands the
// chosen command to the app. A second click while it is open is ignored.
func (a *winApp) showTrayMenu() {
	if a.menuOpen || a.stopping {
		return
	}

	a.menuOpen = true
	defer func() { a.menuOpen = false }()

	a.hidePopover()

	choose := a.chooseMenu
	if choose == nil {
		choose = trackMenu
	}

	command := choose(a.hwnd, a.trayMenu)
	if command == "" {
		return
	}

	if f := a.opts.Tray.OnMenuCommand; f != nil {
		a.trayEvents.post(func() { f(command) })
	}
}

// setTrayMenu replaces the menu; see SetTrayMenu.
func setTrayMenu(items []MenuItem) error {
	return runOnMain(func() error {
		if err := theApp.opts.Tray.checkMenuReceiver(items); err != nil {
			return err
		}

		theApp.trayMenu = items
		return nil
	})
}

// rect is the icon's position on screen.
func (t *trayIcon) rect() (rect, bool) {
	id := notifyIconIdentifier{Wnd: t.app.hwnd, ID: trayIconID}
	id.CbSize = uint32(unsafe.Sizeof(id))

	var r rect
	hr, _, _ := procShellNotifyIconGetRect.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&r)))
	if int32(hr) < 0 || r.Right <= r.Left || r.Bottom <= r.Top {
		return rect{}, false
	}

	return r, true
}

// iconFromPNG builds a size x size icon from a template PNG, black for a
// light taskbar and white for a dark one.
func iconFromPNG(data []byte, size int, light bool) (uintptr, error) {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return 0, err
	}

	pixels := iconPixels(img, size)
	tint(pixels, light)

	return iconFromPixels(pixels, size)
}

// colorIconFromPNG builds a size x size icon from a PNG, keeping its colors, as
// a taskbar overlay badge needs. The template icon of the tray only uses alpha.
func colorIconFromPNG(data []byte, size int) (uintptr, error) {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return 0, err
	}

	return iconFromPixels(iconPixels(img, size), size)
}

// iconFromPixels makes an icon of top-down BGRA rows, as iconPixels returns them.
func iconFromPixels(pixels []byte, size int) (uintptr, error) {
	header := bitmapInfoHeader{
		Width:    int32(size),
		Height:   -int32(size), // top-down rows
		Planes:   1,
		BitCount: 32,
	}
	header.Size = uint32(unsafe.Sizeof(header))

	var bits unsafe.Pointer
	color, _, _ := procCreateDIBSection.Call(0, uintptr(unsafe.Pointer(&header)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if color == 0 || bits == nil {
		return 0, errors.New("shell: create tray icon bitmap")
	}
	defer procDeleteObject.Call(color)

	copy(unsafe.Slice((*byte)(bits), len(pixels)), pixels)

	// The alpha channel decides; the mask only has to exist.
	mask := make([]byte, (size+15)/16*2*size)
	maskBitmap, _, _ := procCreateBitmap.Call(uintptr(size), uintptr(size), 1, 1, uintptr(unsafe.Pointer(&mask[0])))
	if maskBitmap == 0 {
		return 0, errors.New("shell: create tray icon mask")
	}
	defer procDeleteObject.Call(maskBitmap)

	info := iconInfo{Icon: 1, Mask: maskBitmap, Color: color}
	icon, _, err := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&info)))
	if icon == 0 {
		return 0, fmt.Errorf("shell: create tray icon: %w", err)
	}

	return icon, nil
}

// iconPixels scales img to size x size, averaging the source pixels each
// target pixel covers, and returns them as top-down BGRA rows with straight
// alpha, the layout of a 32-bit icon bitmap.
func iconPixels(img image.Image, size int) []byte {
	bounds := img.Bounds()
	sw, sh := bounds.Dx(), bounds.Dy()

	if sw == 0 || sh == 0 || size <= 0 {
		return make([]byte, max(size, 0)*max(size, 0)*4)
	}

	out := make([]byte, size*size*4)

	for ty := 0; ty < size; ty++ {
		y0 := ty * sh / size
		y1 := max((ty+1)*sh/size, y0+1)

		for tx := 0; tx < size; tx++ {
			x0 := tx * sw / size
			x1 := max((tx+1)*sw/size, x0+1)

			// RGBA returns premultiplied 16-bit channels: average those, so
			// transparent pixels do not darken the edges.
			var r, g, b, a, n uint64
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					pr, pg, pb, pa := img.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
					r += uint64(pr)
					g += uint64(pg)
					b += uint64(pb)
					a += uint64(pa)
					n++
				}
			}

			r, g, b, a = r/n, g/n, b/n, a/n

			i := (ty*size + tx) * 4
			if a > 0 {
				out[i+0] = byte(min(b*0xFFFF/a, 0xFFFF) >> 8)
				out[i+1] = byte(min(g*0xFFFF/a, 0xFFFF) >> 8)
				out[i+2] = byte(min(r*0xFFFF/a, 0xFFFF) >> 8)
			}
			out[i+3] = byte(a >> 8)
		}
	}

	return out
}

// tint keeps the alpha of BGRA pixels and paints them black (light) or
// white, like the system's own notification area glyphs.
func tint(pixels []byte, light bool) {
	var c byte = 0xFF
	if light {
		c = 0
	}
	for i := 0; i+3 < len(pixels); i += 4 {
		pixels[i], pixels[i+1], pixels[i+2] = c, c, c
	}
}

// popover is the tray's web view window.
type popover struct {
	window  *shellWindow
	visible bool

	// contentHeight is the page's height in CSS pixels, 0 until it reported.
	contentHeight int

	// anchor is where the icon was when the popover opened. A popover opened
	// from the overflow flyout stays put when the flyout closes.
	anchor rect

	shownAt  time.Time
	hiddenAt time.Time
}

// openPopover creates the popover, hidden, and loads its page.
func (a *winApp) openPopover() error {
	a.creating++
	defer func() {
		a.creating--
		if a.creating == 0 {
			a.wakeForRequests()
		}
	}()

	opts := WindowOptions{
		Title: a.opts.Title, Microphone: a.opts.Microphone,
		Width: a.opts.Tray.Width, Height: a.opts.Tray.Height,
	}
	sw, err := a.newWebView(windowSpec{WindowOptions: opts}, nil)
	if err != nil {
		return err
	}

	sw.popover = true
	hwnd := sw.hwnd
	p := &popover{window: sw}

	// go-webview2 showed the window (cloaked). Hide it, then turn it into a
	// borderless tool window: no caption, no taskbar button. The sizing frame
	// stays for the system shadow and rounded corners; the shell's window
	// procedure gives all of it to the page.
	procShowWindow.Call(hwnd, swHide)
	procSetWindowLongPtr.Call(hwnd, gwlStyle, wsPopup|wsThickFrame|wsClipChildren)
	procSetWindowLongPtr.Call(hwnd, gwlExStyle, wsExToolWindow)

	corner := int32(dwmwcpRound)
	procSetWindowAttribute.Call(hwnd, dwmwaWindowCornerPreference, uintptr(unsafe.Pointer(&corner)), unsafe.Sizeof(corner))
	procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate|swpFrameChanged)

	// Hidden, so the cloak has done its job.
	sw.reveal.close()
	setWebViewVisible(sw.chromium, false)

	// Bound functions run inside WebView2's message event; act after it.
	if err := sw.view.Bind("__shellTray", func(message any) {
		dispatch(func() { a.trayMessage(message) })
	}); err != nil {
		sw.close()
		return fmt.Errorf("shell: bind Windows tray page: %w", err)
	}

	sw.view.Init(trayScript)

	a.popover = p
	sw.view.Navigate(a.opts.trayURL)

	return nil
}

type popoverAction int

const (
	popoverNone popoverAction = iota
	popoverShow
	popoverHide
)

// popoverToggle decides what a click on the icon does.
func popoverToggle(visible bool, sinceShown, sinceHidden time.Duration) popoverAction {
	if visible {
		if sinceShown < popoverSettle {
			return popoverNone
		}
		return popoverHide
	}

	if sinceHidden < popoverSettle {
		return popoverNone
	}

	return popoverShow
}

func (a *winApp) togglePopover() {
	p := a.popover
	if p == nil || p.window.closed {
		return
	}

	now := time.Now()

	switch popoverToggle(p.visible, now.Sub(p.shownAt), now.Sub(p.hiddenAt)) {
	case popoverShow:
		a.showPopover()
	case popoverHide:
		a.hidePopover()
	}
}

// popoverHeight is the popover's height in logical pixels: its page's, at
// most Tray.Height.
func (a *winApp) popoverHeight() int {
	if h := a.popover.contentHeight; h > 0 {
		return min(h, a.opts.Tray.Height)
	}

	return a.opts.Tray.Height
}

// placePopover sizes and positions the popover next to its anchor.
func (a *winApp) placePopover(flags uintptr) {
	icon := a.popover.anchor

	work, monitor, ok := monitorAreas(icon)
	if !ok {
		return
	}

	dpi := monitorDPI(icon)
	scale := func(v int) int32 { return int32(v * dpi / 96) }

	r := popoverRect(icon, work, monitor, scale(a.opts.Tray.Width), scale(a.popoverHeight()), scale(popoverGap))

	procSetWindowPos.Call(a.popover.window.hwnd, hwndTopmost,
		uintptr(r.Left), uintptr(r.Top),
		uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top),
		flags)
}

func (a *winApp) showPopover() {
	p := a.popover

	icon, ok := a.tray.rect()
	if !ok {
		c := cursorPosition()
		icon = rect{Left: c.X, Top: c.Y, Right: c.X + 1, Bottom: c.Y + 1}
	}
	p.anchor = icon

	a.placePopover(swpShowWindow)
	setWebViewVisible(p.window.chromium, true)
	procSetForegroundWindow.Call(p.window.hwnd)
	p.window.chromium.Focus()

	p.visible = true
	p.shownAt = time.Now()
}

func (a *winApp) hidePopover() {
	p := a.popover
	if p == nil || !p.visible {
		return
	}

	p.visible = false
	p.hiddenAt = time.Now()

	setWebViewVisible(p.window.chromium, false)
	procShowWindow.Call(p.window.hwnd, swHide)
}

// trayMessage handles what the popover's page posts: its content height, or
// "close" for an Escape it did not handle.
func (a *winApp) trayMessage(message any) {
	switch m := message.(type) {
	case float64:
		if m > 0 && m < 1<<20 {
			a.setPopoverHeight(int(math.Ceil(m)))
		}
	case string:
		if m == "close" {
			a.hidePopover()
		}
	}
}

// setPopoverHeight follows the page's height. The edge next to the icon stays
// where it is.
func (a *winApp) setPopoverHeight(height int) {
	p := a.popover
	if p == nil || p.window.closed || height <= 0 || height == p.contentHeight {
		return
	}

	p.contentHeight = height

	if p.visible {
		a.placePopover(swpNoActivate)
	}
}

// monitorDPI is the effective DPI of the monitor showing r.
func monitorDPI(r rect) int {
	handle, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&r)), monitorDefaultToNearest)

	if handle != 0 && procGetDpiForMonitor.Find() == nil {
		var x, y uint32
		if hr, _, _ := procGetDpiForMonitor.Call(handle, 0, uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y))); int32(hr) >= 0 && x != 0 {
			return int(x)
		}
	}

	if dpi, _, _ := procGetDpiForSystem.Call(); dpi != 0 {
		return int(dpi)
	}

	return 96
}

type screenEdge int

const (
	edgeBottom screenEdge = iota
	edgeTop
	edgeLeft
	edgeRight
)

// taskbarEdge is the screen edge the taskbar holding icon sits on.
func taskbarEdge(icon, work, monitor rect) screenEdge {
	// The icon sits in the taskbar, outside the work area.
	switch {
	case icon.Top >= work.Bottom:
		return edgeBottom
	case icon.Bottom <= work.Top:
		return edgeTop
	case icon.Left >= work.Right:
		return edgeRight
	case icon.Right <= work.Left:
		return edgeLeft
	}

	// In the overflow flyout, which is inside the work area: the side the
	// taskbar takes from the monitor.
	switch {
	case work.Bottom < monitor.Bottom:
		return edgeBottom
	case work.Top > monitor.Top:
		return edgeTop
	case work.Right < monitor.Right:
		return edgeRight
	case work.Left > monitor.Left:
		return edgeLeft
	}

	// An auto-hiding taskbar takes nothing: the edge nearest the icon.
	edge, best := edgeBottom, monitor.Bottom-icon.Bottom
	for _, c := range []struct {
		edge     screenEdge
		distance int32
	}{
		{edgeTop, icon.Top - monitor.Top},
		{edgeLeft, icon.Left - monitor.Left},
		{edgeRight, monitor.Right - icon.Right},
	} {
		if c.distance < best {
			edge, best = c.edge, c.distance
		}
	}

	return edge
}

// popoverRect places a w x h popover beside the icon, on the side away from
// the taskbar, centered on the icon and kept gap inside the work area. The
// edge facing the taskbar does not depend on h, so a popover that changes its
// height stays attached to the taskbar.
func popoverRect(icon, work, monitor rect, w, h, gap int32) rect {
	cx := (icon.Left + icon.Right) / 2
	cy := (icon.Top + icon.Bottom) / 2

	var x, y int32

	switch taskbarEdge(icon, work, monitor) {
	case edgeBottom:
		x, y = cx-w/2, min(icon.Top, work.Bottom)-gap-h
	case edgeTop:
		x, y = cx-w/2, max(icon.Bottom, work.Top)+gap
	case edgeLeft:
		x, y = max(icon.Right, work.Left)+gap, cy-h/2
	case edgeRight:
		x, y = min(icon.Left, work.Right)-gap-w, cy-h/2
	}

	x = clampEdge(x, work.Left+gap, work.Right-gap-w)
	y = clampEdge(y, work.Top+gap, work.Bottom-gap-h)

	return rect{Left: x, Top: y, Right: x + w, Bottom: y + h}
}

// clampEdge keeps v within [lo, hi], preferring lo when the range is empty.
func clampEdge(v, lo, hi int32) int32 {
	if v > hi {
		v = hi
	}
	if v < lo {
		v = lo
	}
	return v
}
