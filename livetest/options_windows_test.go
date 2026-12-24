//go:build windows

package livetest

import (
	"sync"
	"testing"
	"time"
	"unsafe"

	shell "github.com/adrianliechti/go-shell"
)

var (
	procGetWindowTextW    = user32.NewProc("GetWindowTextW")
	procGetWindowRect     = user32.NewProc("GetWindowRect")
	procSetWindowPos      = user32.NewProc("SetWindowPos")
	procGetWindowLongPtrW = user32.NewProc("GetWindowLongPtrW")
	procGetDpiForSystem   = user32.NewProc("GetDpiForSystem")
)

const (
	gwlStyle       = -16
	wsMaximizeBox  = 0x00010000
	wsThickFrame   = 0x00040000
	swpNoMove      = 0x0002
	swpNoZOrder    = 0x0004
	swpNoActivate  = 0x0010
	slackPixels    = 2
	requestTimeout = 10 * time.Second
)

// served records the requests the app's pages make, in order.
var served requests

type requests struct {
	mu   sync.Mutex
	uris []string
}

func (r *requests) record(uri string) {
	r.mu.Lock()
	r.uris = append(r.uris, uri)
	r.mu.Unlock()
}

func (r *requests) has(uri string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, got := range r.uris {
		if got == uri {
			return true
		}
	}

	return false
}

func windowTitle(hwnd uintptr) string {
	buf := make([]uint16, 256)
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))

	out := make([]rune, 0, n)
	for _, c := range buf[:n] {
		out = append(out, rune(c))
	}

	return string(out)
}

type rect struct{ left, top, right, bottom int32 }

func outerSize(hwnd uintptr) (width, height int) {
	var r rect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	return int(r.right - r.left), int(r.bottom - r.top)
}

func resizeTo(hwnd uintptr, width, height int) {
	procSetWindowPos.Call(hwnd, 0, 0, 0, uintptr(width), uintptr(height), swpNoMove|swpNoZOrder|swpNoActivate)
}

// scaled is what the shell makes of a size in logical pixels.
func scaled(v int) int {
	dpi, _, _ := procGetDpiForSystem.Call()
	if dpi == 0 {
		return v
	}

	return int(float64(v) * float64(dpi) / 96.0)
}

func style(hwnd uintptr) uintptr {
	idx := gwlStyle
	v, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(idx))
	return v
}

func near(got, want int) bool {
	return got >= want-slackPixels && got <= want+slackPixels
}

func TestTitleIsPerWindow(t *testing.T) {
	own := create(t, shell.WindowOptions{Title: "Own title"})
	plain := create(t, shell.WindowOptions{})

	if got := windowTitle(own.Handle()); got != "Own title" {
		t.Errorf("title = %q, want %q", got, "Own title")
	}

	if got := windowTitle(plain.Handle()); got != "livetest" {
		t.Errorf("title = %q, want the app's %q", got, "livetest")
	}
}

func TestWidthAndHeightReplaceTheAppsSize(t *testing.T) {
	plain := create(t, shell.WindowOptions{})
	big := create(t, shell.WindowOptions{Width: 520, Height: 440})

	plainW, plainH := outerSize(plain.Handle())
	bigW, bigH := outerSize(big.Handle())

	// The frame is the same for both, so only the requested size differs.
	if want := scaled(520) - scaled(320); !near(bigW-plainW, want) {
		t.Errorf("width differs by %d, want %d", bigW-plainW, want)
	}

	if want := scaled(440) - scaled(240); !near(bigH-plainH, want) {
		t.Errorf("height differs by %d, want %d", bigH-plainH, want)
	}
}

func TestMinAndMaxSizeBoundTheWindow(t *testing.T) {
	w := create(t, shell.WindowOptions{Width: 400, Height: 300, MinWidth: 300, MinHeight: 200, MaxWidth: 600, MaxHeight: 450})

	resizeTo(w.Handle(), 5000, 5000)
	if gotW, gotH := outerSize(w.Handle()); !near(gotW, scaled(600)) || !near(gotH, scaled(450)) {
		t.Errorf("enlarged to %dx%d, want the maximum %dx%d", gotW, gotH, scaled(600), scaled(450))
	}

	resizeTo(w.Handle(), 10, 10)
	if gotW, gotH := outerSize(w.Handle()); !near(gotW, scaled(300)) || !near(gotH, scaled(200)) {
		t.Errorf("shrunk to %dx%d, want the minimum %dx%d", gotW, gotH, scaled(300), scaled(200))
	}
}

func TestMaximumOnOneAxisLeavesTheOtherFree(t *testing.T) {
	w := create(t, shell.WindowOptions{MaxWidth: 600})

	resizeTo(w.Handle(), 5000, 500)

	gotW, gotH := outerSize(w.Handle())
	if !near(gotW, scaled(600)) {
		t.Errorf("width = %d, want the maximum %d", gotW, scaled(600))
	}

	if !near(gotH, 500) {
		t.Errorf("height = %d, want it untouched at 500", gotH)
	}
}

func TestFixedRemovesTheSizingFrame(t *testing.T) {
	fixed := create(t, shell.WindowOptions{Fixed: true})
	plain := create(t, shell.WindowOptions{})

	if style(plain.Handle())&(wsThickFrame|wsMaximizeBox) != wsThickFrame|wsMaximizeBox {
		t.Fatalf("an ordinary window lost its sizing frame: style %#x", style(plain.Handle()))
	}

	if got := style(fixed.Handle()) & (wsThickFrame | wsMaximizeBox); got != 0 {
		t.Fatalf("a fixed window still has style bits %#x", got)
	}
}

func TestFixedWithMinAndMaxStaysFixed(t *testing.T) {
	// go-webview2 switches the frame back on for every other size hint.
	w := create(t, shell.WindowOptions{Fixed: true, MinWidth: 200, MinHeight: 150, MaxWidth: 500, MaxHeight: 400})

	if got := style(w.Handle()) & (wsThickFrame | wsMaximizeBox); got != 0 {
		t.Fatalf("a fixed window with bounds has style bits %#x", got)
	}
}

func TestPathOpensThatPageWithTheParams(t *testing.T) {
	create(t, shell.WindowOptions{Path: "/settings", Params: map[string]string{"tab": "audio"}})

	deadline := time.Now().Add(requestTimeout)
	for !served.has("/settings?tab=audio") {
		if time.Now().After(deadline) {
			t.Fatalf("the page /settings?tab=audio was never requested; got %v", served.uris)
		}

		time.Sleep(20 * time.Millisecond)
	}
}

func TestInvalidOptionsAreRejectedWithoutOpeningAWindow(t *testing.T) {
	for name, opts := range map[string]shell.WindowOptions{
		"another host":      {Path: "//evil.example/x"},
		"min over max":      {MinWidth: 900, MaxWidth: 800},
		"negative height":   {Height: -1},
		"query in path":     {Path: "/a?b=1"},
		"relative path":     {Path: "settings"},
		"backslash in path": {Path: `/\evil`},
	} {
		if w, err := shell.CreateWindow(opts); err == nil {
			w.Close()
			t.Errorf("%s: CreateWindow succeeded", name)
		}
	}
}
