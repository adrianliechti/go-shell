package shell

import (
	"strings"
	"testing"
)

func TestFloatingOptionsShapeTheSpec(t *testing.T) {
	for name, s := range map[string]WindowOptions{
		"hidden":      {Hidden: true},
		"frameless":   {Frameless: true},
		"transparent": {Transparent: true, Frameless: true},
		"alwaysOnTop": {AlwaysOnTop: true},
		"skipTaskbar": {SkipTaskbar: true},
		"noActivate":  {NoActivate: true},
	} {
		if !s.floating() {
			t.Errorf("%s: the window is not floating", name)
		}
	}

	for name, s := range map[string]WindowOptions{
		"empty":       {},
		"sized":       {Width: 1, Height: 2, MinWidth: 3},
		"titled":      {Title: "T", Path: "/p"},
		"keep inside": {KeepInWorkArea: true, NoSavedPlacement: true},
	} {
		if s.floating() {
			t.Errorf("%s: an ordinary window is floating", name)
		}
	}
}

func TestResolvedSpecIsFloatingLikeTheSpec(t *testing.T) {
	got, err := resolveSpec(Options{}, WindowOptions{NoActivate: true})
	if err != nil {
		t.Fatal(err)
	}

	if !got.floating() || !got.NoActivate {
		t.Fatalf("resolveSpec = %+v, want a floating, non-activating window", got)
	}

	plain, _ := resolveSpec(Options{}, WindowOptions{})
	if plain.floating() {
		t.Fatal("an ordinary window resolved as floating")
	}
}

func TestTransparentNeedsFrameless(t *testing.T) {
	err := (WindowOptions{Transparent: true}).validate()
	if err == nil || !strings.Contains(err.Error(), "Frameless") {
		t.Fatalf("validate = %v, want an error naming Frameless", err)
	}

	if err := (WindowOptions{Transparent: true, Frameless: true}).validate(); err != nil {
		t.Fatalf("a frameless transparent window is valid: %v", err)
	}
}

func TestFramelessCannotBeAnOverlayWindow(t *testing.T) {
	_, err := resolveSpec(Options{TitleBar: TitleBarOptions{Overlay: true}}, WindowOptions{Frameless: true})
	if err == nil || !strings.Contains(err.Error(), "Frameless") {
		t.Fatalf("resolveSpec = %v, want an error naming Frameless", err)
	}
}

func TestHiddenNeedsAHandle(t *testing.T) {
	running.Store(true)
	defer running.Store(false)

	if err := OpenWindow(WindowOptions{Hidden: true}); err == nil || strings.Contains(err.Error(), "not running") {
		t.Fatalf("OpenWindow(Hidden) = %v, want an error that the window could never be shown", err)
	}
}
