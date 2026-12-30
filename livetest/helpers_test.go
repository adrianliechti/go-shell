//go:build windows || (darwin && shell_live)

package livetest

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"

	shell "github.com/adrianliechti/go-shell"
)

func runTestApp(t *testing.T, mode string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, os.Args[0])
	child.Env = append(os.Environ(), "GO_SHELL_LIVE_APP="+mode)
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("%s app: %v (%v) %s", mode, err, ctx.Err(), out)
	}
}

func create(t *testing.T, opts shell.WindowOptions) *shell.Window {
	t.Helper()
	w, err := shell.NewWindow(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	})
	return w
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()

	for range 200 {
		if cond() {
			return
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("timed out waiting for %s", what)
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for a native event")
		panic("unreachable")
	}
}

func TestNewWindowRendererOwnership(t *testing.T) {
	opts := shell.WindowOptions{Hidden: true, Renderer: new(shell.Renderer)}
	invalid := opts
	invalid.Params = map[string]string{"shell_token": "reserved"}
	if w, err := shell.NewWindow(invalid); w != nil || err == nil {
		t.Fatalf("reserved parameter returned window %v, error %v", w, err)
	}

	// A failed request releases its renderer. An open window keeps it until Close.
	first := create(t, opts)
	if w, err := shell.NewWindow(opts); w != nil || err == nil {
		t.Fatalf("renderer in use returned window %v, error %v", w, err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	create(t, opts)
}

func TestWindowCreated(t *testing.T) {
	var handles []uintptr
	w := create(t, shell.WindowOptions{Hidden: true, OnWindowCreated: func(handle uintptr) {
		handles = append(handles, handle)
	}})
	if len(handles) != 1 || handles[0] == 0 || handles[0] != w.Handle() {
		t.Fatalf("setup handles = %v, window = %v", handles, w.Handle())
	}
}

func TestConcurrentWindowClose(t *testing.T) {
	w := create(t, shell.WindowOptions{Hidden: true})
	var group sync.WaitGroup
	start := make(chan struct{})
	for range 8 {
		group.Go(func() {
			<-start
			if _, err := w.Bounds(); err != nil && !errors.Is(err, shell.ErrWindowClosed) {
				t.Errorf("Bounds: %v", err)
			}
			if err := w.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
			if w.Visible() || w.Handle() != 0 {
				t.Error("window is still open after Close")
			}
		})
	}
	close(start)
	group.Wait()
}
