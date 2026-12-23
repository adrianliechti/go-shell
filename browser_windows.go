package shell

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procFindWindow         = user32.NewProc("FindWindowW")
	procSendMessageTimeout = user32.NewProc("SendMessageTimeoutW")
	procAllowForeground    = user32.NewProc("AllowSetForegroundWindow")
)

// Windows starts a process for each file or link. Reserve the profile
// before calling start, and keep it reserved through OnShutdown. Run is on
// the locked main thread, which owns the mutex.
func (b BrowserOptions) launch(args []string, run func(instance string, args, urls []string) error) error {
	if len(args) > 0 {
		switch args[0] {
		case "--register-browser", "--unregister-browser":
			if len(args) != 1 {
				return errors.New("shell: browser registration takes no arguments")
			}
			return b.setRegistered(args[0] == "--register-browser")
		}
	}

	var urls []string
	if len(args) > 0 && (args[0] == "--open-url" || args[0] == "--open-file") {
		raw, err := browserArgument(args)
		if err != nil {
			return err
		}
		urls, args = []string{raw}, nil
	}

	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	key := strings.ToLower(b.ID+"\x00"+b.Profile) + "\x00" + user.User.Sid.String()
	instance := fmt.Sprintf("GoShell.Browser.%x", sha256.Sum256([]byte(key)))
	mutex, err := windows.CreateMutex(nil, false, utf16(`Local\`+instance))
	if err != nil && err != windows.ERROR_ALREADY_EXISTS {
		return fmt.Errorf("shell: reserve browser profile: %w", err)
	}
	defer windows.CloseHandle(mutex)

	// The owner may still be starting, or finishing its last window. Wait
	// for either its hidden window or its mutex, never start a second copy.
	deadline := time.Now().Add(15 * time.Second)
	for {
		state, err := windows.WaitForSingleObject(mutex, 0)
		if err != nil {
			return err
		}
		if state == windows.WAIT_OBJECT_0 || state == windows.WAIT_ABANDONED {
			break
		}
		hwnd, _, _ := procFindWindow.Call(uintptr(unsafe.Pointer(utf16(appWindowClass))), uintptr(unsafe.Pointer(utf16(instance))))
		if hwnd != 0 {
			if len(args) > 0 {
				for _, arg := range args {
					if !browserURL(arg) {
						return errors.New("shell: a running browser only accepts web or HTML file URLs")
					}
				}
				urls = args
			}
			return sendBrowserURLs(hwnd, urls)
		}
		if time.Now().After(deadline) {
			return errors.New("shell: timed out waiting for the running browser")
		}
		time.Sleep(25 * time.Millisecond)
	}
	defer windows.ReleaseMutex(mutex)
	return run(instance, args, urls)
}

// Only the file association accepts paths. A web link cannot become a
// switch, a local document, or a search via command-line splitting.
func browserArgument(args []string) (string, error) {
	if len(args) == 2 {
		raw := args[1]
		switch args[0] {
		case "--open-url":
			if browserURL(raw) && !strings.HasPrefix(strings.ToLower(raw), "file:") {
				return raw, nil
			}
		case "--open-file":
			if filepath.IsAbs(raw) && len(filepath.VolumeName(raw)) == 2 && raw[1] == ':' {
				u := url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(raw)}
				if browserURL(u.String()) {
					return u.String(), nil
				}
			}
		}
	}
	return "", errors.New("shell: invalid browser association argument")
}

const (
	wmCopyData        = 0x004a
	browserMessage    = 0x53485552 // SHUR
	maxBrowserMessage = 1 << 20
)

type copyData struct {
	tag  uintptr
	size uint32
	data *byte
}

func sendBrowserURLs(hwnd uintptr, urls []string) error {
	// A window title alone is not enough to trust a recipient with links.
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(windows.HWND(hwnd), &pid); err != nil {
		return err
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(process)
	name := make([]uint16, 32768)
	n := uint32(len(name))
	if err := windows.QueryFullProcessImageName(process, 0, &name[0], &n); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	from, err := os.Stat(exe)
	if err != nil {
		return err
	}
	to, err := os.Stat(windows.UTF16ToString(name[:n]))
	if err != nil || !os.SameFile(from, to) {
		return errors.New("shell: another executable owns this browser profile")
	}
	data, err := json.Marshal(urls)
	if err != nil || len(data) > maxBrowserMessage {
		return errors.New("shell: invalid browser message")
	}
	// Pass on the right to raise the window after a user clicked a link.
	procAllowForeground.Call(uintptr(pid))
	msg := copyData{tag: browserMessage, size: uint32(len(data)), data: &data[0]}
	var accepted uintptr
	const flags = 0x01 | 0x02 | 0x20 // SMTO_BLOCK | SMTO_ABORTIFHUNG | SMTO_ERRORONEXIT
	ok, _, err := procSendMessageTimeout.Call(hwnd, wmCopyData, 0, uintptr(unsafe.Pointer(&msg)), flags, 5000, uintptr(unsafe.Pointer(&accepted)))
	if ok == 0 && err != syscall.Errno(0) {
		return fmt.Errorf("shell: send links to browser: %w", err)
	}
	if ok == 0 || accepted == 0 {
		return errors.New("shell: running browser did not accept links")
	}
	return nil
}

// WM_COPYDATA owns the buffer until we return. Decode now and give the
// callback only Go-owned strings, never pointers into the sender's data.
func (a *winApp) receiveBrowserURLs(msg *copyData) uintptr {
	if msg == nil || msg.tag != browserMessage || msg.data == nil || msg.size == 0 || msg.size > maxBrowserMessage ||
		a.stopping || quitRequested.Load() || a.opts.OnOpenURLs == nil {
		return 0
	}
	var urls []string
	if json.Unmarshal(unsafe.Slice(msg.data, msg.size), &urls) != nil {
		return 0
	}
	for _, raw := range urls {
		if !browserURL(raw) {
			return 0
		}
	}
	var hooks *windowHooks
	if sw := a.showTarget(); sw != nil {
		sw.bringToFront()
		if len(urls) == 0 {
			return 1
		}
		hooks = sw.hooks
	}
	hooks.openURLs(a.opts.OnOpenURLs, urls)
	return 1
}
