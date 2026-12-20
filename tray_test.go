package shell

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"strings"
	"testing"
)

func testIcon(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 36, 36))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestTrayValidateFillsTheDefaultSize(t *testing.T) {
	tray := &TrayOptions{Icon: testIcon(t)}
	if err := tray.validate(); err != nil {
		t.Fatal(err)
	}
	if tray.Width != 360 || tray.Height != 480 {
		t.Fatalf("size = %dx%d, want 360x480", tray.Width, tray.Height)
	}
}

func TestTrayValidateNeedsAPNGIcon(t *testing.T) {
	for _, icon := range [][]byte{nil, []byte("not a png")} {
		if err := (&TrayOptions{Icon: icon}).validate(); err == nil {
			t.Fatalf("icon %q passed validation", icon)
		}
	}
}

func TestRunChecksTrayOptionsBeforeStarting(t *testing.T) {
	cases := map[string]struct {
		opts Options
		want string
	}{
		"hidden without tray":  {Options{Title: "App", URL: "http://127.0.0.1:1", Hidden: true}, "Hidden requires Tray"},
		"hidden with renderer": {Options{Title: "App", URL: "http://127.0.0.1:1", Hidden: true, Tray: &TrayOptions{Icon: testIcon(t)}, Renderer: &Renderer{}}, "Renderer"},
		"icon missing":         {Options{Title: "App", URL: "http://127.0.0.1:1", Tray: &TrayOptions{}}, "Tray.Icon"},
		"reserved param":       {Options{Title: "App", URL: "http://127.0.0.1:1", Tray: &TrayOptions{Icon: testIcon(t), Params: map[string]string{tokenParam: "x"}}}, tokenParam},
	}

	for name, c := range cases {
		err := Run(c.opts)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: Run = %v, want an error mentioning %q", name, err, c.want)
		}
	}
}

func TestRunKeepsTheCallersTrayOptions(t *testing.T) {
	tray := &TrayOptions{Icon: testIcon(t)}
	Run(Options{Title: "App", URL: "http://127.0.0.1:1", Hidden: true, Tray: tray, Renderer: &Renderer{}})
	if tray.Width != 0 || tray.Height != 0 {
		t.Fatalf("Run changed the caller's tray to %dx%d", tray.Width, tray.Height)
	}
}

func TestShowWindowAndQuitNeedTheShellRunning(t *testing.T) {
	if err := ShowWindow(nil); !errors.Is(err, errWindowNotRunning) {
		t.Fatalf("ShowWindow = %v, want %v", err, errWindowNotRunning)
	}
	Quit() // does nothing without Run
}
