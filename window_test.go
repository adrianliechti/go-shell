package shell

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func TestInitialWindowHideOnClose(t *testing.T) {
	for _, hide := range []bool{false, true} {
		opts := Options{HideOnClose: hide}
		first, err := initialWindow(opts).prepare(opts)
		if err != nil || first.HideOnClose != hide {
			t.Fatalf("initial HideOnClose = %t, %v, want %t", first.HideOnClose, err, hide)
		}
		other, err := new(windowHooks).prepare(opts)
		if err != nil || other.HideOnClose {
			t.Fatalf("additional HideOnClose = %t, %v", other.HideOnClose, err)
		}
	}
}

func TestInitialWindowCreated(t *testing.T) {
	var seen []uintptr
	opts := Options{OnWindowCreated: func(handle uintptr) {
		seen = append(seen, handle)
	}}
	initial := initialWindow(opts)
	initial.created(42)
	initial.created(43)
	other := new(windowHooks)
	if _, err := other.prepare(opts); err != nil {
		t.Fatal(err)
	}
	other.created(44)
	if len(seen) != 1 || seen[0] != 42 {
		t.Fatalf("initial callback received %v", seen)
	}
}

func TestInitialWindowHandle(t *testing.T) {
	if initialWindow(Options{}).window != nil {
		t.Fatal("nobody asked for the handle")
	}
	seen := make(chan *Window, 2)
	initial := initialWindow(Options{OnWindow: func(w *Window) { seen <- w }})
	initial.attach(42, func(*Window) windowControl { return nil })
	if w := <-seen; w != initial.window || w.native != 42 {
		t.Fatalf("got %+v, want the initial window", w)
	}
	initial.closed()
	if !initial.window.closed.Load() {
		t.Fatal("the handle does not know that the window closed")
	}
}

func TestCallbacksRunInOrderOffTheCallersGoroutine(t *testing.T) {
	var c callbacks
	var mu sync.Mutex
	var got []int
	release := make(chan struct{})
	done := make(chan struct{})

	// The first callback blocks: posting must not wait for it.
	c.post(func() { <-release })

	for i := range 50 {
		c.post(func() {
			mu.Lock()
			got = append(got, i)
			mu.Unlock()
		})
	}

	c.post(func() { close(done) })
	close(release)

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("callbacks did not run")
	}

	for i, v := range got {
		if v != i {
			t.Fatalf("callback %d ran at position %d: %v", v, i, got)
		}
	}

	if len(got) != 50 {
		t.Fatalf("ran %d callbacks, want 50", len(got))
	}
}

func TestCallbacksRestartAfterTheQueueDrained(t *testing.T) {
	var c callbacks
	ran := make(chan int, 2)

	c.post(func() { ran <- 1 })
	if v := <-ran; v != 1 {
		t.Fatalf("got %d", v)
	}

	// Wait until the drain goroutine has gone idle, then post again.
	for range 100 {
		c.mu.Lock()
		active := c.active
		c.mu.Unlock()

		if !active {
			break
		}

		time.Sleep(10 * time.Millisecond)
	}

	c.post(func() { ran <- 2 })

	select {
	case v := <-ran:
		if v != 2 {
			t.Fatalf("got %d", v)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a callback posted to an idle queue never ran")
	}
}

func TestClosedMarksTheWindowOnceAndRunsOnClose(t *testing.T) {
	w := new(Window)
	closed := make(chan struct{}, 2)
	hooks := &windowHooks{window: w, WindowOptions: WindowOptions{OnClose: func() { closed <- struct{}{} }}}

	hooks.closed()
	hooks.closed()

	if !w.closed.Load() {
		t.Fatal("the window was not marked closed")
	}

	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("OnClose did not run")
	}

	select {
	case <-closed:
		t.Fatal("OnClose ran twice")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestMethodsOnAClosedWindow(t *testing.T) {
	w := new(Window)
	w.markClosed()

	if err := w.Show(); !errors.Is(err, ErrWindowClosed) {
		t.Fatalf("Show = %v, want %v", err, ErrWindowClosed)
	}

	if err := w.Hide(); !errors.Is(err, ErrWindowClosed) {
		t.Fatalf("Hide = %v, want %v", err, ErrWindowClosed)
	}

	if err := w.Close(); err != nil {
		t.Fatalf("Close = %v, want nil: closing twice is not an error", err)
	}

	if w.Visible() {
		t.Fatal("a closed window is not visible")
	}
}

func TestNewWindowBeforeRun(t *testing.T) {
	want := errWindowNotRunning
	if !desktopSupported {
		want = errors.ErrUnsupported
	}
	var r Renderer
	for _, opts := range []WindowOptions{{}, {Renderer: &r}, {Hidden: true, External: true}} {
		if w, err := NewWindow(opts); w != nil || !errors.Is(err, want) {
			t.Fatalf("NewWindow before Run = %v, %v, want nil, %v", w, err, want)
		}
	}
	if err := r.claim(); err != nil {
		t.Fatalf("NewWindow kept the renderer of a window that did not open: %v", err)
	}
	r.detach()
}

func TestWindowWithoutNativeHandle(t *testing.T) {
	for _, w := range []*Window{nil, {}} {
		if w.Handle() != 0 || w.Visible() || w.Close() != nil {
			t.Fatal("empty handle behaves like an open window")
		}
		if _, err := w.Bounds(); !errors.Is(err, ErrWindowClosed) {
			t.Fatalf("Bounds() = %v, want ErrWindowClosed", err)
		}
		for _, call := range []func() error{w.Show, w.ShowInactive, w.Hide} {
			if err := call(); !errors.Is(err, ErrWindowClosed) {
				t.Fatalf("window method returned %v, want ErrWindowClosed", err)
			}
		}
	}
}

func TestWindowFocusReportsOnlyChanges(t *testing.T) {
	events := make(chan bool, 8)
	w := &windowHooks{WindowOptions: WindowOptions{OnFocusChange: func(focused bool) { events <- focused }}}
	for _, active := range []bool{false, true, true, false, false} {
		w.focusChanged(active)
	}
	w.events.post(func() { close(events) })
	if !<-events || <-events {
		t.Fatal("want one focus and one blur, in order")
	}
	if _, ok := <-events; ok {
		t.Fatal("duplicate focus event")
	}
}
