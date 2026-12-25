package shell

import (
	"errors"
	"testing"
)

func TestDisplayCallsOnAPlatformWithoutThemAreUnsupported(t *testing.T) {
	if desktopSupported {
		t.Skip("supported here")
	}

	if _, err := Displays(); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Displays = %v, want %v", err, errors.ErrUnsupported)
	}

	if _, err := CursorPosition(); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("CursorPosition = %v, want %v", err, errors.ErrUnsupported)
	}

	if _, err := DisplayAt(Point{}); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("DisplayAt = %v, want %v", err, errors.ErrUnsupported)
	}

	err := Run(Options{Title: "App", URL: "http://127.0.0.1:1", OnDisplaysChanged: func() {}})
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Run with OnDisplaysChanged = %v, want %v", err, errors.ErrUnsupported)
	}
}
