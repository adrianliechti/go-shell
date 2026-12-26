//go:build windows

package livetest

import (
	"image"
	"image/color"
	"image/draw"
	"testing"
	"time"

	shell "github.com/adrianliechti/go-shell"
	"golang.org/x/sys/windows"
)

var (
	procGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procGetDC               = user32.NewProc("GetDC")
	procReleaseDC           = user32.NewProc("ReleaseDC")
	gdi32                   = windows.NewLazySystemDLL("gdi32.dll")
	procGetPixel            = gdi32.NewProc("GetPixel")
)

const (
	wsCaption      = 0x00C00000
	wsExToolWindow = 0x00000080
	wsExTopmost    = 0x00000008
	wsExNoActivate = 0x08000000
	gwlExStyle     = -20

	colorRed  = 0x0000FF // COLORREF is 0x00BBGGRR
	colorBlue = 0xFF0000
)

func exStyle(hwnd uintptr) uintptr {
	idx := gwlExStyle
	v, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(idx))
	return v
}

func foreground() uintptr {
	v, _, _ := procGetForegroundWindow.Call()
	return v
}

// screenPixel is the color the desktop shows at a point, windows composited.
func screenPixel(x, y int) uint32 {
	dc, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, dc)

	c, _, _ := procGetPixel.Call(dc, uintptr(x), uintptr(y))
	return uint32(c)
}

func visibleTestWindow(t *testing.T, renderer *shell.Renderer) shell.Rect {
	t.Helper()
	// /float is transparent except for a red square. Detect that square
	// first so an inaccessible desktop can't look like a color mismatch.
	w := create(t, shell.WindowOptions{
		Path: "/float", BackgroundColor: "#123456", Renderer: renderer,
		Frameless: true, AlwaysOnTop: true, NoActivate: true,
		Width: 320, Height: 180,
	})
	r := shell.Rect{X: 250, Y: 200, Width: 320, Height: 180}
	if err := w.SetBounds(r); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(requestTimeout)
	for screenPixel(r.X+20, r.Y+20) != colorRed {
		if time.Now().After(deadline) {
			t.Skip("cannot capture the page on this desktop")
		}
		time.Sleep(20 * time.Millisecond)
	}
	return r
}

func TestWebViewBackground(t *testing.T) {
	r := visibleTestWindow(t, nil)
	if got := screenPixel(r.X+160, r.Y+90); got != 0x563412 {
		t.Fatalf("WebView2 background COLORREF = %#06x, want 0x563412", got)
	}
}

// A header changes height without changing its layer ID or stack order.
// Check both its new content and the strip exposed when it moves down.
func TestResizedSurfaceLayer(t *testing.T) {
	renderer := new(shell.Renderer)
	r := visibleTestWindow(t, renderer)
	s, err := renderer.NewSurface()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	bounds := image.Rect(0, 0, 320, 180)
	for i := range 8 {
		top, height := 0, 82
		fill, center, edge := color.RGBA{R: 255, A: 255}, uint32(colorRed), uint32(colorRed)
		if i%2 != 0 {
			top, height = 20, 84
			fill, center, edge = color.RGBA{B: 255, A: 255}, colorBlue, 0x563412
		}
		im := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), height))
		draw.Draw(im, im.Rect, image.NewUniform(fill), image.Point{}, draw.Src)
		layer := shell.Layer{ID: 1, Bounds: im.Rect.Add(image.Pt(0, top)), Updates: []*image.RGBA{im}}
		if err := s.Present(bounds, []shell.Layer{layer}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "resized layer", func() bool {
			return screenPixel(r.X+160, r.Y+40) == center && screenPixel(r.X+160, r.Y+10) == edge
		})
	}
}

func TestFramelessWindowHasNoTitleBarOrBorderAndTheRequestedSize(t *testing.T) {
	w := create(t, shell.WindowOptions{Frameless: true, Width: 300, Height: 200})

	if got := style(w.Handle()) & (wsCaption | wsThickFrame); got != 0 {
		t.Fatalf("a frameless window has frame style bits %#x", got)
	}

	gotW, gotH := outerSize(w.Handle())
	if !near(gotW, scaled(300)) || !near(gotH, scaled(200)) {
		t.Fatalf("size %dx%d, want exactly the requested %dx%d: no frame is left to add to it", gotW, gotH, scaled(300), scaled(200))
	}
}

func TestSkipTaskbarAlwaysOnTopAndNoActivateAreWindowStyles(t *testing.T) {
	plain := create(t, shell.WindowOptions{})
	if got := exStyle(plain.Handle()) & (wsExToolWindow | wsExTopmost | wsExNoActivate); got != 0 {
		t.Fatalf("an ordinary window has extended style bits %#x", got)
	}

	for name, tt := range map[string]struct {
		opts shell.WindowOptions
		bit  uintptr
	}{
		"SkipTaskbar": {shell.WindowOptions{SkipTaskbar: true}, wsExToolWindow},
		"AlwaysOnTop": {shell.WindowOptions{AlwaysOnTop: true}, wsExTopmost},
		"NoActivate":  {shell.WindowOptions{NoActivate: true}, wsExNoActivate},
	} {
		w := create(t, tt.opts)

		if exStyle(w.Handle())&tt.bit == 0 {
			t.Errorf("%s: extended style %#x lacks %#x", name, exStyle(w.Handle()), tt.bit)
		}
	}
}

func TestHiddenWindowLoadsItsPageButStaysOffScreenUntilShown(t *testing.T) {
	w := create(t, shell.WindowOptions{Hidden: true, Path: "/hidden-page"})

	waitFor(t, "the hidden window's page", func() bool { return served.has("/hidden-page") })

	if w.Visible() {
		t.Fatal("a Hidden window is visible")
	}

	if err := w.ShowInactive(); err != nil {
		t.Fatalf("ShowInactive: %v", err)
	}

	if !w.Visible() {
		t.Fatal("the window did not appear")
	}

	if err := w.Hide(); err != nil {
		t.Fatal(err)
	}

	if w.Visible() {
		t.Fatal("Hide did not hide it")
	}

	if err := w.Show(); err != nil {
		t.Fatalf("Show: %v", err)
	}

	if !w.Visible() {
		t.Fatal("Show did not bring it back")
	}
}

func TestNoActivateWindowsLeaveTheForegroundAlone(t *testing.T) {
	anchor := create(t, shell.WindowOptions{})
	procSetForegroundWindow.Call(anchor.Handle())

	// The strongest check needs one of our windows in front, which Windows only
	// allows when the session lets this process take the foreground. Otherwise
	// whatever app the user is in must stay in front, which still catches a
	// window that grabs the focus but proves less.
	want := foreground()
	if want == anchor.Handle() {
		t.Log("checking with one of the app's own windows in front")
	} else {
		t.Logf("the session keeps %#x (%q) in front; checking that it stays there", want, windowTitle(want))
	}

	opened := create(t, shell.WindowOptions{NoActivate: true, AlwaysOnTop: true, SkipTaskbar: true})
	if got := foreground(); got != want {
		t.Fatalf("opening a NoActivate window moved the foreground to %#x (%q), from %#x; the new window is %#x", got, windowTitle(got), want, opened.Handle())
	}

	if err := opened.Show(); err != nil {
		t.Fatal(err)
	}

	if err := opened.ShowInactive(); err != nil {
		t.Fatal(err)
	}

	if got := foreground(); got != want {
		t.Fatalf("showing a NoActivate window moved the foreground to %#x, from %#x", got, want)
	}

	hidden := create(t, shell.WindowOptions{Hidden: true})
	hidden.ShowInactive()

	if got := foreground(); got != want {
		t.Fatalf("a window opened Hidden moved the foreground to %#x, from %#x", got, want)
	}
}

func TestTransparentWindowShowsWhatIsBehindIt(t *testing.T) {
	const (
		blueX, blueY, blueW, blueH = 300, 200, 480, 360
		floatX, floatY             = 360, 260 // inside the blue window
		floatW, floatH             = 240, 180
	)

	blue := create(t, shell.WindowOptions{Path: "/blue", Frameless: true, AlwaysOnTop: true, NoActivate: true, Width: blueW, Height: blueH})
	if err := blue.SetBounds(shell.Rect{X: blueX, Y: blueY, Width: blueW, Height: blueH}); err != nil {
		t.Fatal(err)
	}

	// Look at the desktop itself, so a locked or remote session that cannot be
	// captured is skipped instead of failing.
	deadline := time.Now().Add(requestTimeout)
	for screenPixel(blueX+10, blueY+10) != colorBlue {
		if time.Now().After(deadline) {
			t.Skipf("the screen shows %#06x, not the blue page: it cannot be captured here", screenPixel(blueX+10, blueY+10))
		}

		time.Sleep(50 * time.Millisecond)
	}

	float := create(t, shell.WindowOptions{Path: "/float", Frameless: true, Transparent: true, AlwaysOnTop: true, NoActivate: true, Width: floatW, Height: floatH})
	if err := float.SetBounds(shell.Rect{X: floatX, Y: floatY, Width: floatW, Height: floatH}); err != nil {
		t.Fatal(err)
	}

	var square, behind uint32
	for deadline := time.Now().Add(requestTimeout); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		square = screenPixel(floatX+20, floatY+20)
		behind = screenPixel(floatX+floatW/2, floatY+floatH/2)

		if square == colorRed && behind == colorBlue {
			return
		}
	}

	t.Fatalf("pixel in the page's red square = %#06x, want %#06x; pixel in its transparent area = %#06x, want the blue window behind it (%#06x)", square, colorRed, behind, colorBlue)
}
