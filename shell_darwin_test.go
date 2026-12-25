package shell

import (
	"testing"
	"time"
)

func TestShutdownRejectsPendingAndNewWindows(t *testing.T) {
	mainQueue.Lock()
	mainQueue.open = true
	mainQueue.Unlock()
	t.Cleanup(func() { shellDrainMain(1) })

	// No AppKit event loop is running. Shutdown must finish both requests.
	var results []<-chan error
	for range 2 {
		result, err := enqueueMain(func() error { t.Error("queued task ran during shutdown"); return nil })
		if err != nil {
			t.Fatal(err)
		}
		results = append(results, result)
	}

	shellDrainMain(1)
	for _, result := range results {
		select {
		case err := <-result:
			if err != errWindowNotRunning {
				t.Errorf("queued window returned %v, want %v", err, errWindowNotRunning)
			}
		default:
			t.Fatal("shutdown left a window request pending")
		}
	}
	if _, err := enqueueMain(func() error { t.Error("queued task ran during shutdown"); return nil }); err != errWindowNotRunning {
		t.Errorf("new window during shutdown returned %v, want %v", err, errWindowNotRunning)
	}
}

func TestNewWindowReleasesRendererOnShutdown(t *testing.T) {
	running.Store(true)
	mainQueue.Lock()
	mainQueue.open = true
	mainQueue.Unlock()
	t.Cleanup(func() {
		running.Store(false)
		shellDrainMain(1)
	})

	var r Renderer
	done := make(chan error, 1)
	go func() {
		w, err := NewWindow(WindowOptions{Renderer: &r, OnClose: func() { t.Error("OnClose ran for a window that did not open") }})
		if w != nil {
			t.Error("shutdown returned a window that did not open")
		}
		done <- err
	}()
	for {
		mainQueue.Lock()
		queued := len(mainQueue.pending)
		mainQueue.Unlock()
		if queued == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if w, err := NewWindow(WindowOptions{Renderer: &r}); w != nil || err != errRendererInUse {
		t.Fatalf("a second window took the opening window's renderer: %v", err)
	}

	// No AppKit event loop is running: shutdown takes the request.
	shellDrainMain(1)
	if err := <-done; err != errWindowNotRunning {
		t.Fatalf("NewWindow returned %v, want %v", err, errWindowNotRunning)
	}
	if err := r.claim(); err != nil {
		t.Fatalf("renderer still taken: %v", err)
	}
}
