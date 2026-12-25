//go:build windows

package livetest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	shell "github.com/adrianliechti/go-shell"
)

const (
	extX, extY, extW, extH = 300, 200, 480, 360
	colorErrorRed          = 0x4444ef // #ef4444 as a COLORREF
)

// themeBackground is the color of the status pages: #181818 or #ffffff.
func themeBackground() uint32 {
	if shell.DarkMode() {
		return 0x181818
	}

	return 0xffffff
}

// externalRequests records what a local web app, another origin than the app's,
// receives.
type externalRequests struct {
	mu      sync.Mutex
	cookies []string
	paths   []string
}

func (r *externalRequests) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.cookies = append(r.cookies, req.Header.Get("Cookie"))
		r.paths = append(r.paths, req.URL.Path)
		r.mu.Unlock()

		http.SetCookie(w, &http.Cookie{Name: "other_app", Value: "1", Path: "/"})
		fmt.Fprint(w, `<!doctype html><title>other app</title><body style="margin:0;background:#00f">`)
	})
}

func (r *externalRequests) seen() (cookies, paths []string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]string(nil), r.cookies...), append([]string(nil), r.paths...)
}

// externalOverBlue opens an external window over a plain blue one, so that what
// the screen shows tells the external page from the one behind it. It skips the
// test where the screen cannot be captured.
func externalOverBlue(t *testing.T) *shell.Window {
	t.Helper()

	blue := create(t, shell.WindowOptions{Path: "/blue", Frameless: true, AlwaysOnTop: true, NoActivate: true, Width: extW, Height: extH})
	if err := blue.SetBounds(shell.Rect{X: extX, Y: extY, Width: extW, Height: extH}); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(requestTimeout)
	for screenPixel(extX+10, extY+10) != colorBlue {
		if time.Now().After(deadline) {
			t.Skipf("the screen shows %#06x, not the blue page: it cannot be captured here", screenPixel(extX+10, extY+10))
		}

		time.Sleep(50 * time.Millisecond)
	}

	ext := create(t, shell.WindowOptions{External: true, Loading: "Starting Prism", Frameless: true, AlwaysOnTop: true, NoActivate: true, Width: extW, Height: extH})
	if err := ext.SetBounds(shell.Rect{X: extX, Y: extY, Width: extW, Height: extH}); err != nil {
		t.Fatal(err)
	}

	return ext
}

func waitForPixel(t *testing.T, what string, x, y int, want uint32) {
	t.Helper()

	var got uint32

	for deadline := time.Now().Add(requestTimeout); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if got = screenPixel(x, y); got == want {
			return
		}
	}

	t.Fatalf("%s: pixel at (%d, %d) = %#06x, want %#06x", what, x, y, got, want)
}

var (
	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
)

// anyPixel looks for a pixel of the color in the external window, in one
// capture of the screen: reading it pixel by pixel takes minutes.
func anyPixel(want uint32) bool {
	const w, h = extW, extH

	screen, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, screen)

	dc, _, _ := procCreateCompatibleDC.Call(screen)
	defer procDeleteDC.Call(dc)

	bitmap, _, _ := procCreateCompatibleBitmap.Call(screen, w, h)
	defer procDeleteObject.Call(bitmap)

	old, _, _ := procSelectObject.Call(dc, bitmap)
	defer procSelectObject.Call(dc, old)

	if r, _, _ := procBitBlt.Call(dc, 0, 0, w, h, screen, extX, extY, 0x00CC0020); r == 0 { // SRCCOPY
		return false
	}

	header := struct {
		Size                   uint32
		Width, Height          int32
		Planes, BitCount       uint16
		Compression, SizeImage uint32
		XPels, YPels           int32
		ClrUsed, ClrImportant  uint32
	}{Width: w, Height: -h, Planes: 1, BitCount: 32}
	header.Size = uint32(unsafe.Sizeof(header))

	pixels := make([]byte, w*h*4)

	// GetDIBits needs the bitmap deselected.
	procSelectObject.Call(dc, old)

	if r, _, _ := procGetDIBits.Call(dc, bitmap, 0, h, uintptr(unsafe.Pointer(&pixels[0])), uintptr(unsafe.Pointer(&header)), 0); r == 0 {
		return false
	}

	b, g, r := byte(want>>16), byte(want>>8), byte(want) // COLORREF is 0x00BBGGRR

	for i := 0; i+3 < len(pixels); i += 4 {
		if pixels[i] == b && pixels[i+1] == g && pixels[i+2] == r {
			return true
		}
	}

	return false
}
func TestExternalWindowShowsALoadingPageThenTheOtherAppWithoutTheAppsCookie(t *testing.T) {
	var requests externalRequests

	server := httptest.NewServer(requests.handler())
	t.Cleanup(server.Close)

	ext := externalOverBlue(t)

	// The loading page, in the theme's colors, not the blue behind the window.
	waitForPixel(t, "loading page", extX+10, extY+10, themeBackground())

	if err := ext.Navigate(server.URL + "/first"); err != nil {
		t.Fatal(err)
	}

	waitForPixel(t, "the other app's page", extX+10, extY+10, colorBlue)

	if err := ext.Navigate(server.URL + "/second"); err != nil {
		t.Fatal(err)
	}

	waitFor(t, "the second request", func() bool { _, paths := requests.seen(); return len(paths) >= 2 })

	cookies, paths := requests.seen()

	for i, c := range cookies {
		if strings.Contains(c, "shell_session") {
			t.Fatalf("request %d to %s carried the app's session cookie: %q", i, paths[i], c)
		}
	}

	if cookies[0] != "" {
		t.Errorf("the first request carried cookies %q, want none", cookies[0])
	}

	if cookies[1] != "other_app=1" {
		t.Errorf("the second request's cookies = %q, want the other app's own cookie: the profile must keep cookies of its own", cookies[1])
	}
}

func TestExternalWindowShowsErrorsAndLoadingAgainInsideTheOtherApp(t *testing.T) {
	var requests externalRequests

	server := httptest.NewServer(requests.handler())
	t.Cleanup(server.Close)

	ext := externalOverBlue(t)

	if err := ext.ShowError("Unable to start Prism", "port 9000 is in use"); err != nil {
		t.Fatal(err)
	}

	waitForPixel(t, "error page", extX+10, extY+10, themeBackground())

	deadline := time.Now().Add(requestTimeout)
	for !anyPixel(colorErrorRed) {
		if time.Now().After(deadline) {
			t.Fatal("the error page shows no red heading")
		}

		time.Sleep(100 * time.Millisecond)
	}

	// After the web app loaded, the status pages still replace it.
	if err := ext.Navigate(server.URL + "/"); err != nil {
		t.Fatal(err)
	}

	waitForPixel(t, "the other app's page", extX+10, extY+10, colorBlue)

	if err := ext.ShowLoading("Restarting Prism"); err != nil {
		t.Fatal(err)
	}

	waitForPixel(t, "loading page again", extX+10, extY+10, themeBackground())
}

func TestOrdinaryWindowsCannotLoadOtherApps(t *testing.T) {
	w := create(t, shell.WindowOptions{Path: "/", Hidden: true})

	if err := w.Navigate("http://127.0.0.1:1/"); err == nil {
		t.Fatal("an ordinary window was navigated to another app")
	}

	if err := w.ShowError("x", "y"); err == nil {
		t.Fatal("an ordinary window showed an error page")
	}
}

func TestExternalWindowRefusesWhatItCannotCombineWith(t *testing.T) {
	if _, err := shell.NewWindow(shell.WindowOptions{External: true, Path: "/settings"}); err == nil {
		t.Error("External with Path was accepted")
	}

	if w, err := shell.NewWindow(shell.WindowOptions{External: true, Renderer: new(shell.Renderer)}); w != nil || err == nil {
		t.Error("External with Renderer was accepted")
	}

	w := create(t, shell.WindowOptions{External: true, Hidden: true})

	for _, bad := range []string{"file:///C:/Windows/win.ini", "javascript:alert(1)", "http://user:pw@127.0.0.1/"} {
		if err := w.Navigate(bad); err == nil {
			t.Errorf("Navigate(%q) was accepted", bad)
		}
	}
}
