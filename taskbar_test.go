package shell

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func solidPNG(t *testing.T, size int, c color.NRGBA) []byte {
	t.Helper()

	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			img.SetNRGBA(x, y, c)
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

func TestAppUserModelIDRules(t *testing.T) {
	for id, ok := range map[string]bool{
		"Company.Product":            true,
		"com.adrianliechti.go-shell": true,
		strings.Repeat("a", 128):     true,
		strings.Repeat("a", 129):     false,
		"":                           false,
		"Company Product":            false,
		"Company.Product\t":          false,
		"Company.\x00Product":        false,
		strings.Repeat("ä", 128):     true,
		strings.Repeat("ä", 129):     false,
		"Company.Product\u00a0Suite": false,
	} {
		err := validateAppUserModelID(id)
		if ok && err != nil {
			t.Errorf("validateAppUserModelID(%q) = %v, want nil", id, err)
		}

		if !ok && err == nil {
			t.Errorf("validateAppUserModelID(%q) accepted", id)
		}
	}
}

func TestRunRejectsABadAppUserModelID(t *testing.T) {
	err := Run(Options{Title: "t", URL: "http://127.0.0.1:1", AppUserModelID: "has space"})
	if err == nil {
		t.Fatal("Run accepted an AppUserModelID with a space")
	}

	if desktopSupported && errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("Run = %v, want a validation error", err)
	}

	if !desktopSupported && !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("Run = %v, want ErrUnsupported", err)
	}
}

type overlayControl struct {
	boundsControl
	pngs  [][]byte
	texts []string
}

func (c *overlayControl) setOverlayIcon(png []byte, description string) error {
	c.pngs = append(c.pngs, png)
	c.texts = append(c.texts, description)

	return nil
}

func TestSetOverlayIconForwardsAndClears(t *testing.T) {
	ctl := &overlayControl{}
	w := new(Window)
	w.attach(1, ctl)

	badge := solidPNG(t, 4, color.NRGBA{R: 255, A: 255})

	if err := w.SetOverlayIcon(badge, "3 unread"); err != nil {
		t.Fatalf("SetOverlayIcon: %v", err)
	}

	if err := w.SetOverlayIcon(nil, ""); err != nil {
		t.Fatalf("clearing: %v", err)
	}

	if len(ctl.pngs) != 2 || !bytes.Equal(ctl.pngs[0], badge) || ctl.texts[0] != "3 unread" || len(ctl.pngs[1]) != 0 {
		t.Fatalf("platform received %d calls: %v", len(ctl.pngs), ctl.texts)
	}
}

func TestSetOverlayIconRejectsWhatIsNotAPNG(t *testing.T) {
	ctl := &overlayControl{}
	w := new(Window)
	w.attach(1, ctl)

	if err := w.SetOverlayIcon([]byte("GIF89a not a png"), "x"); err == nil {
		t.Fatal("accepted data that is not a PNG")
	}

	if len(ctl.pngs) != 0 {
		t.Fatal("bad data reached the platform")
	}
}

func TestSetOverlayIconOnAClosedWindow(t *testing.T) {
	w := new(Window)
	w.attach(1, &overlayControl{})
	w.markClosed()

	if err := w.SetOverlayIcon(nil, ""); !errors.Is(err, ErrWindowClosed) {
		t.Fatalf("SetOverlayIcon on a closed window = %v, want ErrWindowClosed", err)
	}
}
