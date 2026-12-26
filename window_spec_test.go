package shell

import (
	"reflect"
	"strings"
	"testing"
)

func TestWindowBackground(t *testing.T) {
	app := Options{BackgroundColor: "#1245Ab"}
	for _, tc := range []struct {
		window WindowOptions
		want   uint32
	}{
		{WindowOptions{}, 0xff1245ab},
		{WindowOptions{BackgroundColor: "#000000"}, 0xff000000},
		{WindowOptions{BackgroundColor: "#FFFFFF"}, 0xffffffff},
		{WindowOptions{Transparent: true, Frameless: true}, 0},
		{WindowOptions{External: true}, 0},
	} {
		s, err := resolveSpec(app, tc.window)
		if err != nil || s.background != tc.want {
			t.Errorf("window %+v: got %#x, %v, want %#x", tc.window, s.background, err, tc.want)
		}
	}
	for _, bad := range []string{"123456", "#123", "#12345678", "#12xx56", "#+12345"} {
		if _, err := resolveSpec(app, WindowOptions{BackgroundColor: bad}); err == nil {
			t.Errorf("window accepted invalid color %q", bad)
		}
		if err := Run(Options{Title: "test", BackgroundColor: bad}); err == nil || !strings.Contains(err.Error(), "BackgroundColor") {
			t.Errorf("Run with invalid color %q returned %v", bad, err)
		}
	}
}

func TestWindowSpecValidate(t *testing.T) {
	tests := []struct {
		name string
		spec WindowOptions
		want string // empty: valid
	}{
		{"zero", WindowOptions{}, ""},
		{"path", WindowOptions{Path: "/settings"}, ""},
		{"nested path", WindowOptions{Path: "/a/b%20c"}, ""},
		{"relative path", WindowOptions{Path: "settings"}, "Path"},
		{"protocol-relative path", WindowOptions{Path: "//evil.example/x"}, "Path"},
		{"absolute url", WindowOptions{Path: "https://evil.example/"}, "Path"},
		{"query in path", WindowOptions{Path: "/a?b=1"}, "Path"},
		{"fragment in path", WindowOptions{Path: "/a#b"}, "Path"},
		{"backslash in path", WindowOptions{Path: `/\evil.example`}, "Path"},
		{"control character in path", WindowOptions{Path: "/a\x00b"}, "Path"},
		{"negative width", WindowOptions{Width: -1}, "Width"},
		{"negative max height", WindowOptions{MaxHeight: -5}, "MaxHeight"},
		{"min wider than max", WindowOptions{MinWidth: 500, MaxWidth: 400}, "MinWidth"},
		{"min taller than max", WindowOptions{MinHeight: 500, MaxHeight: 400}, "MinHeight"},
		{"min without max", WindowOptions{MinWidth: 500}, ""},
		{"max on one axis", WindowOptions{MaxWidth: 400}, ""},
		{"min equals max", WindowOptions{MinWidth: 400, MaxWidth: 400}, ""},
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

func TestResolveSpecLaysTheWindowOverTheApp(t *testing.T) {
	app := Options{Title: "App", Width: 1280, Height: 800, MinWidth: 640, MinHeight: 480}

	got, err := resolveSpec(app, WindowOptions{})
	if err != nil {
		t.Fatal(err)
	}

	want := WindowOptions{Title: "App", Width: 1280, Height: 800, MinWidth: 640, MinHeight: 480}
	if !reflect.DeepEqual(got.WindowOptions, want) || got.sized {
		t.Fatalf("defaults = %+v, want %+v", got, want)
	}

	got, err = resolveSpec(app, WindowOptions{Title: "Own", Width: 400, Height: 300, MinWidth: 200, MaxWidth: 900, MaxHeight: 700, Fixed: true})
	if err != nil {
		t.Fatal(err)
	}

	want = WindowOptions{Title: "Own", Width: 400, Height: 300, MinWidth: 200, MinHeight: 480, MaxWidth: 900, MaxHeight: 700, Fixed: true}
	if !reflect.DeepEqual(got.WindowOptions, want) || !got.sized {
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
		got, err := resolveSpec(Options{Microphone: tt.app}, WindowOptions{Microphone: tt.window})
		if err != nil {
			t.Fatal(err)
		}

		if got.Microphone != tt.want {
			t.Errorf("app=%v window=%v: microphone = %v, want %v", tt.app, tt.window, got.Microphone, tt.want)
		}
	}
}

func TestResolveSpecRefusesAFixedOverlayWindow(t *testing.T) {
	_, err := resolveSpec(Options{TitleBar: TitleBarOptions{Overlay: true}}, WindowOptions{Fixed: true})
	if err == nil || !strings.Contains(err.Error(), "Fixed") {
		t.Fatalf("resolveSpec = %v, want an error about Fixed", err)
	}

	if _, err := resolveSpec(Options{TitleBar: TitleBarOptions{Overlay: true}}, WindowOptions{}); err != nil {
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

func TestNewWindowRejectsInvalidOptions(t *testing.T) {
	if !desktopSupported {
		t.Skip("requires a desktop platform")
	}
	running.Store(true)
	defer running.Store(false)

	for name, opts := range map[string]WindowOptions{
		"path":     {Path: "//evil.example"},
		"external": {External: true, Params: map[string]string{"a": "b"}},
		"bounds":   {MinWidth: 900, MaxWidth: 800},
	} {
		w, err := NewWindow(opts)
		if w != nil || err == nil || err == errWindowNotRunning {
			t.Errorf("%s: NewWindow = %v, %v, want nil and a validation error", name, w, err)
		}
	}
}

func TestWindowAddressPreservesEscapesAndDoesNotLeakTheToken(t *testing.T) {
	const start = "http://127.0.0.1:8000/?shell_token=abc"
	opts := WindowOptions{Path: "/a%20b/c%2Fd", Params: map[string]string{"tab": "a b"}}
	got, err := opts.address(start)
	if err != nil || got != "http://127.0.0.1:8000/a%20b/c%2Fd?shell_token=abc&tab=a+b" {
		t.Fatalf("window address = %q, %v", got, err)
	}
	got, err = (WindowOptions{External: true}).address(start)
	if err != nil || got != "" {
		t.Fatalf("external window received %q, %v", got, err)
	}
}

func TestResolveSpecValidatesInheritedLimitsAndPermissions(t *testing.T) {
	app := Options{MinWidth: 500, MinHeight: 400, Microphone: true}
	for _, spec := range []WindowOptions{{MaxWidth: 400}, {MaxHeight: 200}} {
		if _, err := resolveSpec(app, spec); err == nil {
			t.Errorf("accepted conflicting size limits for %+v", spec)
		}
	}
	spec, err := resolveSpec(app, WindowOptions{External: true})
	if err != nil || spec.Microphone {
		t.Fatalf("external window got %+v, %v", spec, err)
	}
}
