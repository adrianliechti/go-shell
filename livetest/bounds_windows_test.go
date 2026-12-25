//go:build windows

package livetest

import (
	"testing"
	"unsafe"

	shell "github.com/adrianliechti/go-shell"
)

var (
	procShowWindow      = user32.NewProc("ShowWindow")
	procIsZoomed        = user32.NewProc("IsZoomed")
	procGetCursorPos    = user32.NewProc("GetCursorPos")
	procMonitorFromPt   = user32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW = user32.NewProc("GetMonitorInfoW")
)

const (
	wmMoving   = 0x0216
	swMaximize = 3
	swRestore  = 9
)

type monitorInfo struct {
	size    uint32
	monitor rect
	work    rect
	flags   uint32
}

// cursorWorkArea is the work area of the display under the pointer, the one
// the shell clamps to.
func cursorWorkArea(t *testing.T) rect {
	t.Helper()

	var pt struct{ x, y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))

	handle, _, _ := procMonitorFromPt.Call(uintptr(uint64(uint32(pt.x))|uint64(uint32(pt.y))<<32), 2)
	info := monitorInfo{size: uint32(unsafe.Sizeof(monitorInfo{}))}

	if ok, _, _ := procGetMonitorInfoW.Call(handle, uintptr(unsafe.Pointer(&info))); ok == 0 {
		t.Fatal("GetMonitorInfo failed")
	}

	return info.work
}

// proposeMove sends the message Windows sends while the user drags a window and
// returns the rectangle the window answers with.
func proposeMove(hwnd uintptr, r rect) (rect, uintptr) {
	result, _, _ := procSendMessage.Call(hwnd, wmMoving, 0, uintptr(unsafe.Pointer(&r)))
	return r, result
}

func isZoomed(hwnd uintptr) bool {
	v, _, _ := procIsZoomed.Call(hwnd)
	return v != 0
}

func TestSetBoundsAndBoundsRoundTrip(t *testing.T) {
	w := create(t, shell.WindowOptions{})
	want := shell.Rect{X: 120, Y: 140, Width: 480, Height: 360}

	if err := w.SetBounds(want); err != nil {
		t.Fatalf("SetBounds: %v", err)
	}

	got, err := w.Bounds()
	if err != nil {
		t.Fatalf("Bounds: %v", err)
	}

	if got != want {
		t.Fatalf("Bounds = %+v, want %+v", got, want)
	}

	gotW, gotH := outerSize(w.Handle())
	if gotW != want.Width || gotH != want.Height {
		t.Fatalf("the native window is %dx%d, want %dx%d", gotW, gotH, want.Width, want.Height)
	}
}

func TestSetBoundsMovesAHiddenWindowWithoutShowingIt(t *testing.T) {
	w := create(t, shell.WindowOptions{})

	if err := w.Hide(); err != nil {
		t.Fatal(err)
	}

	want := shell.Rect{X: 200, Y: 220, Width: 410, Height: 330}
	if err := w.SetBounds(want); err != nil {
		t.Fatalf("SetBounds: %v", err)
	}

	if w.Visible() {
		t.Fatal("SetBounds showed a hidden window")
	}

	if got, err := w.Bounds(); err != nil || got != want {
		t.Fatalf("Bounds = %+v, %v; want %+v", got, err, want)
	}
}

func TestBoundsOfAMaximizedWindowIsWhereItReturnsTo(t *testing.T) {
	w := create(t, shell.WindowOptions{})
	normal := shell.Rect{X: 150, Y: 160, Width: 500, Height: 380}

	if err := w.SetBounds(normal); err != nil {
		t.Fatal(err)
	}

	procShowWindow.Call(w.Handle(), swMaximize)
	t.Cleanup(func() { procShowWindow.Call(w.Handle(), swRestore) })

	if !isZoomed(w.Handle()) {
		t.Fatal("the window did not maximize")
	}

	if got, err := w.Bounds(); err != nil || got != normal {
		t.Fatalf("Bounds of a maximized window = %+v, %v; want the restore rectangle %+v", got, err, normal)
	}

	changed := shell.Rect{X: 300, Y: 310, Width: 520, Height: 400}
	if err := w.SetBounds(changed); err != nil {
		t.Fatalf("SetBounds while maximized: %v", err)
	}

	if !isZoomed(w.Handle()) {
		t.Fatal("SetBounds took the window out of its maximized state")
	}

	if got, err := w.Bounds(); err != nil || got != changed {
		t.Fatalf("Bounds = %+v, %v; want %+v", got, err, changed)
	}
}

func TestBoundsNeedPositiveSizeAndAnOpenWindow(t *testing.T) {
	w := create(t, shell.WindowOptions{})

	for _, r := range []shell.Rect{{Width: 0, Height: 100}, {Width: 100, Height: 0}, {Width: -5, Height: 100}} {
		if err := w.SetBounds(r); err == nil {
			t.Errorf("SetBounds(%+v) succeeded", r)
		}
	}

	w.Close()

	if _, err := w.Bounds(); err == nil {
		t.Error("Bounds of a closed window succeeded")
	}

	if err := w.SetBounds(shell.Rect{Width: 100, Height: 100}); err == nil {
		t.Error("SetBounds of a closed window succeeded")
	}
}

func TestKeepInWorkAreaClampsADrag(t *testing.T) {
	w := create(t, shell.WindowOptions{KeepInWorkArea: true})
	work := cursorWorkArea(t)

	// 300x200, hanging over the bottom-right corner.
	proposed := rect{work.right - 50, work.bottom - 50, work.right + 250, work.bottom + 150}
	got, handled := proposeMove(w.Handle(), proposed)

	if handled != 1 {
		t.Fatalf("WM_MOVING answered %d, want 1 (handled)", handled)
	}

	want := rect{work.right - 300, work.bottom - 200, work.right, work.bottom}
	if got != want {
		t.Fatalf("clamped to %+v, want %+v", got, want)
	}
}

func TestWorkAreaInsetsLetAMarginReachBeyondTheEdge(t *testing.T) {
	w := create(t, shell.WindowOptions{KeepInWorkArea: true, WorkAreaInsets: shell.Insets{Right: 20, Bottom: 20}})
	work := cursorWorkArea(t)

	proposed := rect{work.right - 50, work.bottom - 50, work.right + 250, work.bottom + 150}
	got, _ := proposeMove(w.Handle(), proposed)

	want := rect{work.right - 280, work.bottom - 180, work.right + 20, work.bottom + 20}
	if got != want {
		t.Fatalf("clamped to %+v, want %+v", got, want)
	}
}

func TestADragIsFreeWithoutKeepInWorkArea(t *testing.T) {
	w := create(t, shell.WindowOptions{})
	work := cursorWorkArea(t)

	proposed := rect{work.right - 50, work.bottom - 50, work.right + 250, work.bottom + 150}
	got, handled := proposeMove(w.Handle(), proposed)

	if handled == 1 || got != proposed {
		t.Fatalf("the move was limited (handled=%d, rect=%+v) although KeepInWorkArea is off", handled, got)
	}
}

func TestSetBoundsIsNotLimitedByKeepInWorkArea(t *testing.T) {
	w := create(t, shell.WindowOptions{KeepInWorkArea: true})
	work := cursorWorkArea(t)

	want := shell.Rect{X: int(work.right) - 50, Y: int(work.bottom) - 50, Width: 300, Height: 200}
	if err := w.SetBounds(want); err != nil {
		t.Fatal(err)
	}

	if got, err := w.Bounds(); err != nil || got != want {
		t.Fatalf("Bounds = %+v, %v; want %+v, an explicit placement the app chose", got, err, want)
	}
}
