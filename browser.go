package shell

import (
	"errors"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"
)

// BrowserOptions identifies a web browser. ID is the stable bundle ID,
// Name the display name and Description a short description for Settings.
type BrowserOptions struct {
	ID, Name, Description string

	// Profile distinguishes independent instances on Windows. Leave it
	// empty for a browser with one profile.
	Profile string
}

// RunBrowser is Run for apps that handle web links. Call it on the main
// goroutine before opening the profile. start builds the options for the
// primary instance and receives the app's own command-line arguments. Set
// Options.OnOpenURLs to accept links and file URLs from the OS.
//
// On macOS, build with appbundle -browser. Launch Services routes links to
// the running app. On Windows, run the installed executable once with
// --register-browser and again with --unregister-browser before removal.
// Those commands and secondary launches return without calling start.
// Registration never changes the user's default.
func RunBrowser(b BrowserOptions, start func(args []string) Options) error {
	if b.ID == "" || b.Name == "" || strings.ContainsAny(b.ID+b.Name, "\x00\\/") {
		return errors.New("shell: a browser needs an ID and a name without path separators")
	}
	if start == nil {
		return errors.New("shell: RunBrowser requires a start function")
	}
	if b.Description == "" {
		b.Description = b.Name
	}
	return b.launch(os.Args[1:], func(instance string, args, urls []string) error {
		opts := start(args)
		if opts.OnOpenURLs == nil {
			return errors.New("shell: RunBrowser requires OnOpenURLs")
		}
		opts.instance = instance
		if len(urls) > 0 {
			opts.OnOpenURLs(urls)
		}
		return Run(opts)
	})
}

// Browser associations are external input. Only accept web links and
// local HTML documents. In particular, neither commands nor other URL
// schemes should make their way to an app's address bar.
func browserURL(raw string) bool {
	if strings.ContainsAny(raw, "\x00\r\n\t") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch u.Scheme {
	case "http", "https":
		return u.Hostname() != ""
	case "file":
		if u.User != nil || u.Host != "" && !strings.EqualFold(u.Host, "localhost") ||
			!strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") || strings.ContainsRune(u.Path, 0) {
			return false
		}
		// The extensions of public.html and public.xhtml on macOS.
		switch strings.ToLower(path.Ext(u.Path)) {
		case ".html", ".htm", ".shtml", ".shtm", ".xhtml", ".xhtm", ".xht":
			return true
		}
	}
	return false
}

func (w *windowHooks) openURLs(fallback func([]string), urls []string) {
	if len(urls) != 0 {
		urls = slices.DeleteFunc(urls, func(raw string) bool { return !browserURL(raw) })
		if len(urls) == 0 {
			return
		}
	}
	if w != nil && w.onOpenURLs != nil {
		w.onOpenURLs(urls)
	} else if fallback != nil {
		fallback(urls)
	}
}
