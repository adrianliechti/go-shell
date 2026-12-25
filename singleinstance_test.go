package shell

import (
	"errors"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func TestInstanceKeyIsStableDistinctAndSafeInKernelNames(t *testing.T) {
	a := instanceKey("com.example.app", "S-1-5-21|1")

	if a != instanceKey("com.example.app", "S-1-5-21|1") {
		t.Fatal("the key changes between calls")
	}

	for name, other := range map[string]string{
		"another app":     instanceKey("com.example.other", "S-1-5-21|1"),
		"another user":    instanceKey("com.example.app", "S-1-5-22|1"),
		"another session": instanceKey("com.example.app", "S-1-5-21|2"),
		// The separator keeps "ab"+"c" and "a"+"bc" apart.
		"shifted boundary": instanceKey("com.example.ap", "pS-1-5-21|1"),
	} {
		if other == a {
			t.Errorf("%s gets the same key", name)
		}
	}

	if !regexp.MustCompile(`^[0-9a-f]{24}$`).MatchString(a) {
		t.Fatalf("key %q is not 24 hex digits", a)
	}

	// Backslashes and other characters of an app name must not reach the object name.
	if k := instanceKey(`..\..\evil\name`, "x"); strings.ContainsAny(k, `\/.`) {
		t.Fatalf("key %q has path characters", k)
	}
}

func TestSingleInstanceOptionsAreChecked(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		err := Run(Options{Title: "App", URL: "http://127.0.0.1:1", SingleInstance: "x"})
		if !errors.Is(err, errors.ErrUnsupported) {
			t.Fatalf("Run = %v, want %v", err, errors.ErrUnsupported)
		}

		return
	}

	err := Run(Options{Title: "App", URL: "http://127.0.0.1:1", OnSecondInstance: func([]string) {}})
	if err == nil || !strings.Contains(err.Error(), "needs SingleInstance") {
		t.Errorf("OnSecondInstance alone: %v", err)
	}

	err = Run(Options{Title: "App", URL: "http://127.0.0.1:1", SingleInstance: strings.Repeat("x", 201)})
	if err == nil || !strings.Contains(err.Error(), "200") {
		t.Errorf("a very long name: %v", err)
	}
}
