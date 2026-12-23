package shell

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func TestBrowserArguments(t *testing.T) {
	for _, test := range []struct {
		input []string
		want  string
	}{
		{[]string{"--open-url", "https://example.com/a%20b?x=1&y=2#part"}, "https://example.com/a%20b?x=1&y=2#part"},
		{[]string{"--open-file", `C:\My pages\a #100%.html`}, "file:///C:/My%20pages/a%20%23100%25.html"},
		{[]string{"--open-file", `C:\Zürich\index.HTM`}, "file:///C:/Z%C3%BCrich/index.HTM"},
		{[]string{"--open-file", `\\server\share\a.html`}, ""},
		{[]string{"--open-file", `\\?\C:\a.html`}, ""},
		{[]string{"--open-file", `C:a.htm`}, ""},
		{[]string{"--open-file", "https://example.org/a.html"}, ""},
		{[]string{"--open-file", `C:\windows\test.txt`}, ""},
		{[]string{"--open-url", "FILE:///C:/source.html"}, ""},
		{[]string{"--open-url", "javascript:alert(1)"}, ""},
		{[]string{"--open-url", "https://example.org", "--register-browser"}, ""},
		{[]string{"--open-url"}, ""},
	} {
		got, err := browserArgument(test.input)
		if got != test.want || (err == nil) != (test.want != "") {
			t.Errorf("browserArgument(%v) = %q, %v, want %q", test.input, got, err, test.want)
		}
	}
}

func TestBrowserRejectsInvalidMessages(t *testing.T) {
	a := &winApp{opts: Options{OnOpenURLs: func(urls []string) {
		t.Errorf("delivered invalid message %q", urls)
	}}}
	for _, raw := range []string{`not JSON`, `["--register-browser"]`, `["https://example.org/","file://server/doc.html"]`, `["javascript:alert(1)"]`} {
		data := []byte(raw)
		msg := copyData{tag: browserMessage, size: uint32(len(data)), data: &data[0]}
		if a.receiveBrowserURLs(&msg) != 0 {
			t.Errorf("accepted %s", raw)
		}
	}
	data := []byte("[]")
	for _, msg := range []*copyData{
		nil,
		{tag: browserMessage, size: 2},
		{tag: browserMessage, size: maxBrowserMessage + 1, data: &data[0]},
		{tag: 0, size: 2, data: &data[0]},
	} {
		if a.receiveBrowserURLs(msg) != 0 {
			t.Errorf("accepted malformed WM_COPYDATA: %+v", msg)
		}
	}
}

// Run against an isolated subtree, never against the actual applications
// or defaults. An update can change the installed path before the old
// package's uninstall hook runs.
func TestBrowserRegistry(t *testing.T) {
	path := fmt.Sprintf(`Software\GoShellTest-%d-%d`, os.Getpid(), time.Now().UnixNano())
	root, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		root.Close()
		proc := windows.NewLazySystemDLL("advapi32.dll").NewProc("RegDeleteTreeW")
		if status, _, _ := proc.Call(uintptr(registry.CURRENT_USER), uintptr(unsafe.Pointer(utf16(path)))); status != 0 {
			t.Errorf("clean registry fixture: %d", status)
		}
	}()
	b := BrowserOptions{ID: "com.example.test", Name: "Test Browser", Description: "A test browser"}
	const old = `C:\Apps\v1\Test Browser.exe`
	const exe = `C:\Apps\v2\Test Browser.exe`
	for _, path := range []string{old, exe, exe} {
		if err := b.updateRegistration(root, path, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.updateRegistration(root, old, false); err != nil {
		t.Fatal(err)
	}
	foreign := b
	foreign.ID = "com.example.other"
	if err := foreign.updateRegistration(root, exe, true); err == nil {
		t.Error("replaced the name of another application")
	}
	for _, v := range b.registration(exe) {
		got, err := registeredString(root, v.key, v.name)
		if err != nil || got != v.value {
			t.Errorf("%s %q = %q, %v, want %q", v.key, v.name, got, err, v.value)
		}
	}
	for range 2 {
		if err := b.updateRegistration(root, exe, false); err != nil {
			t.Fatal(err)
		}
	}
	for _, v := range b.registration(exe) {
		if _, err := registeredString(root, v.key, v.name); !errors.Is(err, registry.ErrNotExist) {
			t.Errorf("%s %q remains after unregister, err = %v", v.key, v.name, err)
		}
	}
}

func TestBrowserActivation(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	const cold = "https://example.org/first"
	const warm = "https://example.org/a%20b?x=1&y=2#second"
	const file = "file:///C:/My%20pages/a%20%23100%25.html"
	b := BrowserOptions{ID: "com.example.activation", Name: "Browser Test", Profile: os.Getenv("SHELL_TEST_BROWSER_CHILD")}
	if b.Profile != "" {
		for _, args := range [][]string{{"--open-url", warm}, {"--open-file", `C:\My pages\a #100%.html`}} {
			if err := b.launch(args, func(string, []string, []string) error {
				return errors.New("second process opened the profile")
			}); err != nil {
				t.Fatal(err)
			}
		}
		return
	}

	b.Profile = fmt.Sprint(os.Getpid())
	err := b.launch([]string{"--open-url", cold}, func(instance string, args, urls []string) error {
		if len(args) != 0 || !slices.Equal(urls, []string{cold}) {
			t.Fatalf("startup: args %q, URLs %q", args, urls)
		}
		// Run just the hidden Win32 window and its message loop. WebView2
		// isn't needed for activation or for the second process.
		var received []string
		a := &winApp{opts: Options{Title: b.Name, instance: instance, Tray: &TrayOptions{},
			OnOpenURLs: func(links []string) { received = append(received, links...) }}}
		if err := a.start(); err != nil {
			return err
		}
		defer a.finish()
		defer quitRequested.Store(false)
		done := make(chan error, 1)
		go func() {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestBrowserActivation$", "-test.timeout=30s")
			cmd.Env = append(os.Environ(), "SHELL_TEST_BROWSER_CHILD="+b.Profile)
			out, err := cmd.CombinedOutput()
			if err != nil {
				err = fmt.Errorf("%w: %s", err, out)
			}
			done <- err
			quit()
		}()
		a.loop()
		if err := <-done; err != nil {
			return err
		}
		if !slices.Equal(received, []string{warm, file}) {
			t.Fatalf("received %q, want %q and %q", received, warm, file)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
