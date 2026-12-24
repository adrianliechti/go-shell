package shell

import (
	"strings"
	"testing"
)

func TestFloatingOptionsShapeTheSpec(t *testing.T) {
	spec := specOf(WindowOptions{Hidden: true, Frameless: true, Transparent: true, AlwaysOnTop: true, SkipTaskbar: true, NoActivate: true})
	want := windowSpec{hidden: true, frameless: true, transparent: true, alwaysOnTop: true, skipTaskbar: true, noActivate: true}

	if spec != want {
		t.Fatalf("specOf = %+v, want %+v", spec, want)
	}

	for name, s := range map[string]windowSpec{
		"hidden":      {hidden: true},
		"frameless":   {frameless: true},
		"transparent": {transparent: true, frameless: true},
		"alwaysOnTop": {alwaysOnTop: true},
		"skipTaskbar": {skipTaskbar: true},
		"noActivate":  {noActivate: true},
	} {
		if !s.floating() {
			t.Errorf("%s: the window is not floating", name)
		}
	}

	for name, s := range map[string]windowSpec{
		"empty":       {},
		"sized":       {width: 1, height: 2, minWidth: 3},
		"titled":      {title: "T", path: "/p"},
		"keep inside": {keepInWorkArea: true, noSavedPlacement: true},
	} {
		if s.floating() {
			t.Errorf("%s: an ordinary window is floating", name)
		}
	}
}

func TestResolvedSpecIsFloatingLikeTheSpec(t *testing.T) {
	got, err := resolveSpec(Options{}, windowSpec{noActivate: true})
	if err != nil {
		t.Fatal(err)
	}

	if !got.floating() || !got.noActivate {
		t.Fatalf("resolveSpec = %+v, want a floating, non-activating window", got)
	}

	plain, _ := resolveSpec(Options{}, windowSpec{})
	if plain.floating() {
		t.Fatal("an ordinary window resolved as floating")
	}
}

func TestTransparentNeedsFrameless(t *testing.T) {
	err := (windowSpec{transparent: true}).validate()
	if err == nil || !strings.Contains(err.Error(), "Frameless") {
		t.Fatalf("validate = %v, want an error naming Frameless", err)
	}

	if err := (windowSpec{transparent: true, frameless: true}).validate(); err != nil {
		t.Fatalf("a frameless transparent window is valid: %v", err)
	}
}

func TestFramelessCannotBeAnOverlayWindow(t *testing.T) {
	_, err := resolveSpec(Options{TitleBar: TitleBarOptions{Overlay: true}}, windowSpec{frameless: true})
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
