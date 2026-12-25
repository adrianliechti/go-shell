//go:build windows

package livetest

import (
	"os"
	"testing"
	"time"
	"unsafe"

	shell "github.com/adrianliechti/go-shell"
)

var (
	procWindowFromPoint = user32.NewProc("WindowFromPoint")
	procGetAncestor     = user32.NewProc("GetAncestor")
	procSetCursorPos    = user32.NewProc("SetCursorPos")
)

const gaRoot = 2

type screenPoint struct{ x, y int32 }

func cursor() screenPoint {
	var p screenPoint
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	return p
}

// topWindowAt is the top-level window that would receive the mouse at a point.
func topWindowAt(x, y int) uintptr {
	hit, _, _ := procWindowFromPoint.Call(uintptr(uint64(uint32(int32(x))) | uint64(uint32(int32(y)))<<32))
	if hit == 0 {
		return 0
	}

	root, _, _ := procGetAncestor.Call(hit, gaRoot)
	return root
}

func waitForWindowAt(t *testing.T, what string, x, y int, want uintptr) {
	t.Helper()

	var got uintptr
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if got = topWindowAt(x, y); got == want {
			return
		}
	}

	t.Fatalf("%s: the mouse at (%d,%d) goes to window %#x, want %#x", what, x, y, got, want)
}

// overlay opens a blue window with a transparent, always-on-top window over its
// middle, whose page has a red 40x40 square in its top-left corner.
func overlay(t *testing.T) (blue, float *shell.Window, over shell.Rect) {
	t.Helper()

	// Keep the backdrop above other desktop windows so hit-testing can reach it.
	blue = create(t, shell.WindowOptions{Path: "/blue", Frameless: true, AlwaysOnTop: true, NoActivate: true, Width: 480, Height: 360})
	if err := blue.SetBounds(shell.Rect{X: 300, Y: 200, Width: 480, Height: 360}); err != nil {
		t.Fatal(err)
	}

	float = create(t, shell.WindowOptions{Path: "/float", Frameless: true, Transparent: true, AlwaysOnTop: true, NoActivate: true, Width: 240, Height: 180})
	over = shell.Rect{X: 360, Y: 260, Width: 240, Height: 180}
	if err := float.SetBounds(over); err != nil {
		t.Fatal(err)
	}

	return blue, float, over
}

func TestClickThroughLetsTheMouseReachTheWindowBehindAndKeepsDrawing(t *testing.T) {
	blue, float, over := overlay(t)
	centerX, centerY := over.X+over.Width/2, over.Y+over.Height/2

	waitForWindowAt(t, "before click-through", centerX, centerY, float.Handle())

	if err := float.SetClickThrough(true); err != nil {
		t.Fatalf("SetClickThrough: %v", err)
	}

	// With no interactive region, the whole window lets the mouse through.
	waitForWindowAt(t, "click-through without regions", centerX, centerY, blue.Handle())
	waitForWindowAt(t, "click-through, over the red square", over.X+20, over.Y+20, blue.Handle())

	// Still drawn: the red square on top, the blue window behind the rest.
	deadline := time.Now().Add(requestTimeout)
	for screenPixel(over.X+20, over.Y+20) != colorRed || screenPixel(centerX, centerY) != colorBlue {
		if time.Now().After(deadline) {
			t.Skipf("the screen shows %#06x and %#06x; it cannot be captured here", screenPixel(over.X+20, over.Y+20), screenPixel(centerX, centerY))
		}

		time.Sleep(50 * time.Millisecond)
	}

	if err := float.SetClickThrough(false); err != nil {
		t.Fatal(err)
	}

	waitForWindowAt(t, "after click-through is off", centerX, centerY, float.Handle())

	if screenPixel(over.X+20, over.Y+20) != colorRed || screenPixel(centerX, centerY) != colorBlue {
		t.Fatal("the window stopped drawing correctly when click-through went off")
	}
}

func TestInteractiveRegionsTakeTheMouseOnlyWhilePointerIsOverThem(t *testing.T) {
	if os.Getenv("GOSHELL_LIVETEST_NO_CURSOR") == "1" {
		t.Skip("GOSHELL_LIVETEST_NO_CURSOR=1: this test moves the mouse pointer for a moment")
	}

	blue, float, over := overlay(t)

	original := cursor()
	t.Cleanup(func() { procSetCursorPos.Call(uintptr(original.x), uintptr(original.y)) })

	square := shell.Rect{X: 0, Y: 0, Width: 40, Height: 40}
	if err := float.SetInteractiveRegions([]shell.Rect{square}); err != nil {
		t.Fatal(err)
	}

	if err := float.SetClickThrough(true); err != nil {
		t.Fatal(err)
	}

	insideX, insideY := over.X+20, over.Y+20
	outsideX, outsideY := over.X+150, over.Y+120

	move := func(x, y int) { procSetCursorPos.Call(uintptr(x), uintptr(y)) }

	move(outsideX, outsideY)
	waitForWindowAt(t, "pointer outside the region", outsideX, outsideY, blue.Handle())

	move(insideX, insideY)
	waitForWindowAt(t, "pointer over the region", insideX, insideY, float.Handle())

	move(outsideX, outsideY)
	waitForWindowAt(t, "pointer left the region again", outsideX, outsideY, blue.Handle())

	// Moving the regions takes effect at once, without the pointer moving.
	if err := float.SetInteractiveRegions([]shell.Rect{{X: 100, Y: 100, Width: 100, Height: 60}}); err != nil {
		t.Fatal(err)
	}

	waitForWindowAt(t, "pointer inside the new region", outsideX, outsideY, float.Handle())

	if err := float.SetInteractiveRegions(nil); err != nil {
		t.Fatal(err)
	}

	waitForWindowAt(t, "regions cleared", outsideX, outsideY, blue.Handle())
}

func TestClickThroughFromTheStartOfAHiddenWindow(t *testing.T) {
	// Switching it on while hidden, then showing it, must not leave it solid.
	blue, float, over := overlay(t)
	centerX, centerY := over.X+over.Width/2, over.Y+over.Height/2

	float.Hide()

	if err := float.SetClickThrough(true); err != nil {
		t.Fatal(err)
	}

	if err := float.ShowInactive(); err != nil {
		t.Fatal(err)
	}

	waitForWindowAt(t, "shown after click-through was set", centerX, centerY, blue.Handle())
}
