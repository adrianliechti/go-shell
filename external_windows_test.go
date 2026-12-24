//go:build windows

package shell

import (
	"net/url"
	"runtime"
	"testing"
	"unsafe"
)

func TestExternalWindowAllowsItsOriginAndItsOwnStatusPagesOnly(t *testing.T) {
	e := &externalState{}

	if e.allow("http://127.0.0.1:9000/", false) {
		t.Fatal("an external window with no page yet allowed navigating to a web app")
	}

	base, _ := url.Parse("http://127.0.0.1:9000/start")
	e.base = *base

	for raw, want := range map[string]bool{
		"http://127.0.0.1:9000/other?x=1": true,
		"blob:http://127.0.0.1:9000/id":   true,
		"http://127.0.0.1:9001/":          false, // another port is another app
		"http://localhost:9000/":          false,
		"https://127.0.0.1:9000/":         false,
		"https://example.com/":            false,
		"file:///C:/Windows/win.ini":      false,
		"data:text/html,<b>page</b>":      false, // not one the shell asked for
	} {
		if got := e.allow(raw, false); got != want {
			t.Errorf("allow(%q) = %v, want %v", raw, got, want)
		}
	}

	e.status = 1

	if !e.allow("data:text/html;charset=utf-8,%3Chtml%3E", false) {
		t.Error("the status page the shell asked for was refused")
	}

	if e.allow("data:text/html;charset=utf-8,%3Chtml%3E", false) {
		t.Error("a second data page was allowed after the one that was asked for")
	}

	e.status = 1

	if e.allow("data:text/html,x", true) {
		t.Error("a popup was allowed to open a data page")
	}
}

func TestExternalNavigationRoutingWithTheNativeEvents(t *testing.T) {
	base, _ := url.Parse("http://127.0.0.1:9000/")

	for _, test := range []struct {
		name, uri          string
		popup, cancel      bool
		internal, external string
	}{
		{name: "same app", uri: "http://127.0.0.1:9000/page"},
		{name: "another origin", uri: "https://example.com/", cancel: true, external: "https://example.com/"},
		{name: "another local app", uri: "http://127.0.0.1:9001/", cancel: true, external: "http://127.0.0.1:9001/"},
		{name: "status page", uri: "data:text/html;charset=utf-8,x"},
		{name: "popup to the same app", uri: "http://127.0.0.1:9000/popup", popup: true, internal: "http://127.0.0.1:9000/popup"},
		{name: "popup to another origin", uri: "https://example.com/", popup: true, external: "https://example.com/"},
	} {
		t.Run(test.name, func(t *testing.T) {
			state := &externalState{base: *base, status: 1}
			core := &testNavigationCore{comObject: comObject{vtbl: &testNavigationCoreVtbl}}

			var queue []func()

			var internal, external string

			stop, err := subscribeNavigationAllowing(&core.comObject, state.allow,
				func(f func()) { queue = append(queue, f) },
				func(s string) { internal = s }, func(s string) { external = s })
			if err != nil {
				t.Fatal(err)
			}

			t.Cleanup(stop)

			h := core.navigation
			if test.popup {
				h = core.popup
			}

			args := &testNavigationArgs{comObject: comObject{vtbl: &testNavigationArgsVtbl}, uri: test.uri}

			runtime.GC()

			if hr := (*comObject)(unsafe.Pointer(h)).call(3, uintptr(unsafe.Pointer(core)), uintptr(unsafe.Pointer(args))); hr != 0 {
				t.Fatalf("Invoke: HRESULT %#x", hr)
			}

			if args.cancelled != test.cancel || args.handled != test.popup {
				t.Fatalf("cancelled=%t, handled=%t; want %t, %t", args.cancelled, args.handled, test.cancel, test.popup)
			}

			for _, f := range queue {
				f()
			}

			if internal != test.internal || external != test.external {
				t.Errorf("routed internally to %q and externally to %q; want %q and %q", internal, external, test.internal, test.external)
			}
		})
	}
}

func TestExternalWindowsGetAProfileOfTheirOwn(t *testing.T) {
	a := &winApp{dataPath: `C:\Cache\App`}
	a.opts.Title = "App"

	if got := a.profilePath(resolvedSpec{}); got != `C:\Cache\App` {
		t.Errorf("profile of an ordinary window = %q", got)
	}

	external := a.profilePath(resolvedSpec{external: true})
	if external == a.dataPath || external == "" {
		t.Errorf("profile of an external window = %q: it must differ from the app's %q", external, a.dataPath)
	}

	a.dataPath = ""
	if got := a.profilePath(resolvedSpec{external: true}); got == "" {
		t.Error("with no cache directory an external window fell back to the default profile, shared with the app")
	}
}
