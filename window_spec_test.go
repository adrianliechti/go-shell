package shell

import (
	"strings"
	"testing"
)

func TestWindowSpecValidate(t *testing.T) {
	tests := []struct {
		name string
		spec windowSpec
		want string // empty: valid
	}{
		{"zero", windowSpec{}, ""},
		{"path", windowSpec{path: "/settings"}, ""},
		{"nested path", windowSpec{path: "/a/b%20c"}, ""},
		{"relative path", windowSpec{path: "settings"}, "Path"},
		{"protocol-relative path", windowSpec{path: "//evil.example/x"}, "Path"},
		{"absolute url", windowSpec{path: "https://evil.example/"}, "Path"},
		{"query in path", windowSpec{path: "/a?b=1"}, "Path"},
		{"fragment in path", windowSpec{path: "/a#b"}, "Path"},
		{"backslash in path", windowSpec{path: `/\evil.example`}, "Path"},
		{"control character in path", windowSpec{path: "/a\x00b"}, "Path"},
		{"negative width", windowSpec{width: -1}, "Width"},
		{"negative max height", windowSpec{maxHeight: -5}, "MaxHeight"},
		{"min wider than max", windowSpec{minWidth: 500, maxWidth: 400}, "MinWidth"},
		{"min taller than max", windowSpec{minHeight: 500, maxHeight: 400}, "MinHeight"},
		{"min without max", windowSpec{minWidth: 500}, ""},
		{"max on one axis", windowSpec{maxWidth: 400}, ""},
		{"min equals max", windowSpec{minWidth: 400, maxWidth: 400}, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.spec.validate()

			switch {
			case tt.want == "" && err != nil:
				t.Fatalf("validate = %v, want nil", err)
			case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
				t.Fatalf("validate = %v, want an error mentioning %q", err, tt.want)
			}
		})
	}
}

func TestSpecOfCopiesEveryPerWindowOption(t *testing.T) {
	got := specOf(WindowOptions{Title: "T", Path: "/p", Width: 1, Height: 2, MinWidth: 3, MinHeight: 4, MaxWidth: 5, MaxHeight: 6, Fixed: true, Microphone: true})
	want := windowSpec{title: "T", path: "/p", width: 1, height: 2, minWidth: 3, minHeight: 4, maxWidth: 5, maxHeight: 6, fixed: true, microphone: true}

	if got != want {
		t.Fatalf("specOf = %+v, want %+v", got, want)
	}

	if specOf(WindowOptions{Params: map[string]string{"a": "b"}, Auxiliary: true, HideOnClose: true}) != (windowSpec{}) {
		t.Fatal("options that are not per-window shape leaked into the spec")
	}
}

func TestResolveSpecLaysTheWindowOverTheApp(t *testing.T) {
	app := Options{Title: "App", Width: 1280, Height: 800, MinWidth: 640, MinHeight: 480}

	got, err := resolveSpec(app, windowSpec{})
	if err != nil {
		t.Fatal(err)
	}

	if want := (windowSpec{title: "App", width: 1280, height: 800, minWidth: 640, minHeight: 480}); got != want {
		t.Fatalf("defaults = %+v, want %+v", got, want)
	}

	got, err = resolveSpec(app, windowSpec{title: "Own", width: 400, height: 300, minWidth: 200, maxWidth: 900, maxHeight: 700, fixed: true})
	if err != nil {
		t.Fatal(err)
	}

	want := windowSpec{title: "Own", width: 400, height: 300, minWidth: 200, minHeight: 480, maxWidth: 900, maxHeight: 700, fixed: true, sized: true}
	if got != want {
		t.Fatalf("overrides = %+v, want %+v (an unset axis keeps the app's)", got, want)
	}
}

func TestResolveSpecMicrophoneCanBeAddedNotRemoved(t *testing.T) {
	for _, tt := range []struct{ app, window, want bool }{
		{false, false, false},
		{false, true, true},
		{true, false, true},
		{true, true, true},
	} {
		got, err := resolveSpec(Options{Microphone: tt.app}, windowSpec{microphone: tt.window})
		if err != nil {
			t.Fatal(err)
		}

		if got.microphone != tt.want {
			t.Errorf("app=%v window=%v: microphone = %v, want %v", tt.app, tt.window, got.microphone, tt.want)
		}
	}
}

func TestResolveSpecRefusesAFixedOverlayWindow(t *testing.T) {
	_, err := resolveSpec(Options{TitleBar: TitleBarOptions{Overlay: true}}, windowSpec{fixed: true})
	if err == nil || !strings.Contains(err.Error(), "Fixed") {
		t.Fatalf("resolveSpec = %v, want an error about Fixed", err)
	}

	if _, err := resolveSpec(Options{TitleBar: TitleBarOptions{Overlay: true}}, windowSpec{}); err != nil {
		t.Fatalf("an overlay window that is not fixed must stay valid: %v", err)
	}
}

func TestWithPath(t *testing.T) {
	tests := []struct{ address, path, want string }{
		{"http://127.0.0.1:8080/", "", "http://127.0.0.1:8080/"},
		{"http://127.0.0.1:8080/", "/settings", "http://127.0.0.1:8080/settings"},
		{"http://127.0.0.1:8080/?shell_token=abc", "/settings", "http://127.0.0.1:8080/settings?shell_token=abc"},
		{"http://127.0.0.1:8080/old/page?a=1&b=2", "/new", "http://127.0.0.1:8080/new?a=1&b=2"},
		{"http://127.0.0.1:8080/", "/a b/ü", "http://127.0.0.1:8080/a%20b/%C3%BC"},
	}

	for _, tt := range tests {
		got, err := withPath(tt.address, tt.path)
		if err != nil || got != tt.want {
			t.Errorf("withPath(%q, %q) = %q, %v; want %q", tt.address, tt.path, got, err, tt.want)
		}
	}
}

func TestOpenWindowRejectsAnInvalidSpecBeforeOpeningAnything(t *testing.T) {
	running.Store(true)
	defer running.Store(false)

	for name, opts := range map[string]WindowOptions{
		"path":   {Path: "//evil.example"},
		"bounds": {MinWidth: 900, MaxWidth: 800},
	} {
		if err := OpenWindow(opts); err == nil || !strings.Contains(err.Error(), "shell:") {
			t.Errorf("%s: OpenWindow = %v, want a validation error", name, err)
		}
	}
}

func TestHooksWithOnlyASpecAreNotEmpty(t *testing.T) {
	if (&windowHooks{spec: windowSpec{title: "T"}}).empty() {
		t.Fatal("hooks that carry the window's options reported as empty")
	}

	var none *windowHooks
	if none.windowSpec() != (windowSpec{}) {
		t.Fatal("a window without hooks must use the app's defaults")
	}
}

func TestWindowAddressPreservesEscapesAndDoesNotLeakTheToken(t *testing.T) {
	const start = "http://127.0.0.1:8000/?shell_token=abc"
	w := &windowHooks{spec: windowSpec{path: "/a%20b/c%2Fd"}}
	got, err := windowAddress(start, map[string]string{"tab": "a b"}, w)
	if err != nil || got != "http://127.0.0.1:8000/a%20b/c%2Fd?shell_token=abc&tab=a+b" {
		t.Fatalf("window address = %q, %v", got, err)
	}
	got, err = windowAddress(start, nil, &windowHooks{spec: windowSpec{external: true}})
	if err != nil || got != "" {
		t.Fatalf("external window received %q, %v", got, err)
	}
}

func TestResolveSpecValidatesInheritedLimitsAndPermissions(t *testing.T) {
	app := Options{MinWidth: 500, MinHeight: 400, Microphone: true}
	for _, spec := range []windowSpec{{maxWidth: 400}, {maxHeight: 200}} {
		if _, err := resolveSpec(app, spec); err == nil {
			t.Errorf("accepted conflicting size limits for %+v", spec)
		}
	}
	spec, err := resolveSpec(app, windowSpec{external: true})
	if err != nil || spec.microphone {
		t.Fatalf("external window got %+v, %v", spec, err)
	}
}
