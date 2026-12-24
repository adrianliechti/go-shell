//go:build windows

package livetest

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"syscall"
	"testing"
	"unsafe"

	shell "github.com/adrianliechti/go-shell"
	"golang.org/x/sys/windows"
)

var (
	shell32                  = windows.NewLazySystemDLL("shell32.dll")
	procGetExplicitAppUserID = shell32.NewProc("GetCurrentProcessExplicitAppUserModelID")
	ole32                    = windows.NewLazySystemDLL("ole32.dll")
	procCoTaskMemFree        = ole32.NewProc("CoTaskMemFree")
)

func badge(t *testing.T, c color.NRGBA) []byte {
	t.Helper()

	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.SetNRGBA(x, y, c)
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

func TestAppUserModelIDIsSetBeforeTheFirstWindow(t *testing.T) {
	var id *uint16

	hr, _, _ := procGetExplicitAppUserID.Call(uintptr(unsafe.Pointer(&id)))
	if int32(hr) < 0 || id == nil {
		t.Fatalf("GetCurrentProcessExplicitAppUserModelID: HRESULT %#x", uint32(hr))
	}

	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(id)))

	if got := syscall.UTF16ToString(unsafe.Slice(id, 128)); got != appUserModelID {
		t.Fatalf("AppUserModelID = %q, want %q", got, appUserModelID)
	}
}

func TestOverlayIconBadgesTheTaskbarButton(t *testing.T) {
	w := create(t, shell.WindowOptions{Title: "badge", Path: "/"})

	if err := w.Show(); err != nil {
		t.Fatalf("Show: %v", err)
	}

	// The taskbar may take a moment to know the button of a window just shown.
	var err error

	waitFor(t, "the taskbar accepting the overlay icon", func() bool {
		err = w.SetOverlayIcon(badge(t, color.NRGBA{R: 255, A: 255}), "3 unread")
		return err == nil
	})

	if err := w.SetOverlayIcon(nil, ""); err != nil {
		t.Fatalf("clearing the overlay icon: %v", err)
	}
}

func TestOverlayIconNeedsATaskbarButton(t *testing.T) {
	w := create(t, shell.WindowOptions{Title: "no button", Path: "/", Hidden: true, SkipTaskbar: true})

	if err := w.SetOverlayIcon(badge(t, color.NRGBA{B: 255, A: 255}), "x"); err == nil {
		t.Fatal("a window with SkipTaskbar accepted an overlay icon")
	}

	if err := w.SetOverlayIcon(nil, ""); err != nil {
		t.Fatalf("clearing on a window without a button should be harmless: %v", err)
	}
}

func TestOverlayIconRejectsNonPNG(t *testing.T) {
	w := create(t, shell.WindowOptions{Title: "bad badge", Path: "/", Hidden: true})

	if err := w.SetOverlayIcon([]byte("not a png"), "x"); err == nil {
		t.Fatal("accepted data that is not a PNG")
	}
}

func TestOverlayIconOnAClosedWindow(t *testing.T) {
	w := create(t, shell.WindowOptions{Title: "gone", Path: "/", Hidden: true})
	w.Close()

	if err := w.SetOverlayIcon(nil, ""); err != shell.ErrWindowClosed {
		t.Fatalf("SetOverlayIcon after Close = %v, want ErrWindowClosed", err)
	}
}

const appUserModelID = "com.adrianliechti.go-shell.livetest"
