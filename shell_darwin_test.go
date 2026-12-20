package shell

import (
	"testing"
	"time"
)

func TestShutdownRejectsPendingAndNewWindows(t *testing.T) {
	windowQueue.Lock()
	windowQueue.startURL = "http://localhost/"
	windowQueue.Unlock()
	t.Cleanup(func() { shellDrainWindowRequests(1) })

	// No AppKit event loop is running. Shutdown must finish both requests.
	var results []<-chan error
	for range 2 {
		result, err := enqueueWindow(nil, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		results = append(results, result)
	}

	shellDrainWindowRequests(1)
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
	if _, err := enqueueWindow(nil, false, nil); err != errWindowNotRunning {
		t.Errorf("new window during shutdown returned %v, want %v", err, errWindowNotRunning)
	}
}

func TestOpenWindowReleasesTheRendererOfAWindowThatDidNotOpen(t *testing.T) {
	running.Store(true)
	windowQueue.Lock()
	windowQueue.startURL = "http://localhost/"
	windowQueue.Unlock()
	t.Cleanup(func() {
		running.Store(false)
		shellDrainWindowRequests(1)
	})

	var r Renderer
	done := make(chan error, 1)
	go func() {
		done <- OpenWindow(WindowOptions{Renderer: &r, OnClose: func() { t.Error("OnClose ran for a window that did not open") }})
	}()
	for {
		windowQueue.Lock()
		queued := len(windowQueue.pending)
		windowQueue.Unlock()
		if queued == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if err := OpenWindow(WindowOptions{Renderer: &r}); err != errRendererInUse {
		t.Fatalf("a second window took the opening window's renderer: %v", err)
	}

	// No AppKit event loop is running: shutdown takes the request.
	shellDrainWindowRequests(1)
	if err := <-done; err != errWindowNotRunning {
		t.Fatalf("OpenWindow returned %v, want %v", err, errWindowNotRunning)
	}
	if err := r.claim(); err != nil {
		t.Fatalf("renderer still taken: %v", err)
	}
}
