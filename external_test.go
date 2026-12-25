package shell

import (
	"errors"
	"strings"
	"testing"
)

func TestExternalAddressesAreHTTPWithAHostAndNoCredentials(t *testing.T) {
	for raw, ok := range map[string]bool{
		"http://127.0.0.1:9000/":         true,
		"https://example.com/path?q=1#f": true,
		"http://localhost:9000":          true,
		"file:///C:/Windows/win.ini":     false,
		"javascript:alert(1)":            false,
		"data:text/html,<b>x</b>":        false,
		"ftp://example.com/":             false,
		"http:///nohost":                 false,
		"//example.com/":                 false,
		"/relative":                      false,
		"http://user:pw@127.0.0.1:9000/": false,
		"http://user@127.0.0.1:9000/":    false,
		"":                               false,
		"http://%zz/":                    false,
		"http://127.0.0.1/" + strings.Repeat("a", 2100): false,
	} {
		_, err := validateExternalURL(raw)
		if ok && err != nil {
			t.Errorf("validateExternalURL(%q) = %v, want nil", raw, err)
		}

		if !ok && err == nil {
			t.Errorf("validateExternalURL(%q) accepted", raw)
		}
	}
}

func TestStatusPageEscapesWhatItShows(t *testing.T) {
	page := statusPageHTML(false, pageStatus{heading: `<script>alert(1)</script>`, message: `a "quoted" & <b>bold</b>`, failed: true})

	for _, bad := range []string{"<script>", "<b>bold</b>"} {
		if strings.Contains(page, bad) {
			t.Errorf("status page contains %q unescaped", bad)
		}
	}

	if !strings.Contains(page, "&lt;script&gt;alert(1)&lt;/script&gt;") || !strings.Contains(page, "&amp;") {
		t.Errorf("status page lacks the escaped text:\n%s", page)
	}
}

func TestStatusPageFollowsTheTheme(t *testing.T) {
	dark := statusPageHTML(true, pageStatus{heading: "Starting"})
	light := statusPageHTML(false, pageStatus{heading: "Starting"})

	if !strings.Contains(dark, "background: #181818") || !strings.Contains(dark, "color-scheme: dark") {
		t.Error("the dark page is not dark")
	}

	if !strings.Contains(light, "background: #ffffff") || !strings.Contains(light, "color-scheme: light") {
		t.Error("the light page is not light")
	}
}

func TestLoadingPageIsASpinnerAndAnErrorIsText(t *testing.T) {
	loading := statusPageHTML(false, pageStatus{heading: "Starting Prism", message: "one moment"})
	if !strings.Contains(loading, `role="status" aria-label="Starting Prism. one moment"`) || !strings.Contains(loading, `class="spinner"`) || strings.Contains(loading, "<h1>") {
		t.Errorf("loading page:\n%s", loading)
	}

	bare := statusPageHTML(false, pageStatus{heading: "Loading"})
	if !strings.Contains(bare, `aria-label="Loading"`) {
		t.Errorf("a label alone is not announced as it is:\n%s", bare)
	}

	failed := statusPageHTML(false, pageStatus{heading: "Unable to start Prism", message: "port in use", failed: true})
	if !strings.Contains(failed, "<h1>Unable to start Prism</h1>") || !strings.Contains(failed, "<p>port in use</p>") || strings.Contains(failed, `class="spinner" aria-hidden`) {
		t.Errorf("error page:\n%s", failed)
	}

	if !strings.Contains(failed, "#ef4444") {
		t.Error("the error is not red")
	}
}

type statusControl struct {
	boundsControl
	navigated []string
	statuses  []pageStatus
}

func (c *statusControl) navigate(address string) error {
	c.navigated = append(c.navigated, address)
	return nil
}

func (c *statusControl) showStatus(s pageStatus) error {
	c.statuses = append(c.statuses, s)
	return nil
}

func externalWindow(ctl windowControl) *Window {
	w := new(Window)
	w.external = true
	w.attach(1, ctl)

	return w
}

func TestNavigateAndStatusPagesForwardToTheExternalWindow(t *testing.T) {
	ctl := &statusControl{}
	w := externalWindow(ctl)

	if err := w.Navigate("http://127.0.0.1:9000/app"); err != nil {
		t.Fatal(err)
	}

	if err := w.ShowLoading("Restarting"); err != nil {
		t.Fatal(err)
	}

	if err := w.ShowError("Unable to start", "port in use"); err != nil {
		t.Fatal(err)
	}

	if len(ctl.navigated) != 1 || ctl.navigated[0] != "http://127.0.0.1:9000/app" {
		t.Errorf("navigated = %v", ctl.navigated)
	}

	want := []pageStatus{{heading: "Restarting"}, {heading: "Unable to start", message: "port in use", failed: true}}
	if len(ctl.statuses) != 2 || ctl.statuses[0] != want[0] || ctl.statuses[1] != want[1] {
		t.Errorf("statuses = %+v, want %+v", ctl.statuses, want)
	}
}

func TestNavigateRefusesAddressesAnExternalWindowMustNotLoad(t *testing.T) {
	ctl := &statusControl{}
	w := externalWindow(ctl)

	for _, raw := range []string{"file:///C:/secret.txt", "javascript:alert(1)", "http://user:pw@127.0.0.1/", ""} {
		if err := w.Navigate(raw); err == nil {
			t.Errorf("Navigate(%q) succeeded", raw)
		}
	}

	if len(ctl.navigated) != 0 {
		t.Fatalf("a refused address reached the platform: %v", ctl.navigated)
	}
}

func TestOrdinaryWindowsAreNotExternal(t *testing.T) {
	ctl := &statusControl{}
	w := new(Window)
	w.attach(1, ctl)

	for name, err := range map[string]error{
		"Navigate":    w.Navigate("http://127.0.0.1:9000/"),
		"ShowLoading": w.ShowLoading("x"),
		"ShowError":   w.ShowError("x", "y"),
	} {
		if !errors.Is(err, errNotExternal) {
			t.Errorf("%s on an ordinary window = %v, want errNotExternal", name, err)
		}
	}

	if len(ctl.navigated)+len(ctl.statuses) != 0 {
		t.Fatal("an ordinary window was navigated")
	}
}

func TestExternalMethodsOnAClosedWindow(t *testing.T) {
	w := externalWindow(&statusControl{})
	w.markClosed()

	for name, err := range map[string]error{
		"Navigate":    w.Navigate("http://127.0.0.1:9000/"),
		"ShowLoading": w.ShowLoading("x"),
		"ShowError":   w.ShowError("x", "y"),
	} {
		if !errors.Is(err, ErrWindowClosed) {
			t.Errorf("%s on a closed window = %v, want ErrWindowClosed", name, err)
		}
	}
}

func TestExternalOptionsAreValidated(t *testing.T) {
	for name, opts := range map[string]WindowOptions{
		"path":       {External: true, Path: "/settings"},
		"microphone": {External: true, Microphone: true},
		"loading":    {Loading: "x"},
	} {
		if err := opts.validate(); err == nil {
			t.Errorf("%s: invalid options accepted", name)
		}
	}

	if err := (WindowOptions{External: true, Loading: "Starting Prism", Title: "Prism"}).validate(); err != nil {
		t.Errorf("valid external options: %v", err)
	}
}

func TestExternalWindowsIgnoreTheAppsTitleBarOverlay(t *testing.T) {
	app := Options{Title: "App", TitleBar: TitleBarOptions{Overlay: true}}

	spec, err := resolveSpec(app, WindowOptions{External: true, Fixed: true})
	if err != nil {
		t.Fatalf("a fixed external window under an overlay app: %v", err)
	}

	if spec.overlay || !spec.External {
		t.Fatalf("resolved = %+v, want external without overlay", spec)
	}

	if _, err := resolveSpec(app, WindowOptions{Fixed: true}); err == nil {
		t.Fatal("a fixed ordinary window under an overlay app was accepted")
	}
}

func TestOpenWindowRefusesExternal(t *testing.T) {
	if !desktopSupported {
		t.Skip("external windows require a desktop platform")
	}

	running.Store(true)
	defer running.Store(false)

	if err := OpenWindow(WindowOptions{External: true}); err == nil || !strings.Contains(err.Error(), "CreateWindow") {
		t.Fatalf("OpenWindow External = %v, want an error naming CreateWindow", err)
	}

	if _, err := CreateWindow(WindowOptions{External: true, Params: map[string]string{"a": "b"}}); err == nil {
		t.Fatal("External with Params was accepted")
	}
}
