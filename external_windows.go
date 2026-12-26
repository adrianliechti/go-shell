package shell

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// An External window shows another web app. It keeps its own state, apart from
// the app's windows.

// externalState is what an External window knows of the page it shows. It is
// used on the main thread only.
type externalState struct {
	// base is the origin the window stays on; empty until Navigate.
	base url.URL

	// status counts the status pages the shell asked the web view for that its
	// navigation policy has not yet let through.
	status int
}

// allow decides whether the web view may navigate to rawURL: within the
// origin of the page, and to the status pages the shell itself shows. A
// popup is never a status page.
func (e *externalState) allow(rawURL string, popup bool) bool {
	if isAppNavigation(&e.base, rawURL) {
		return true
	}

	if !popup && e.status > 0 && strings.HasPrefix(rawURL, "data:text/html") {
		e.status--
		return true
	}

	return false
}

// profilePath is the folder of the web profile a window uses. External windows
// get one of their own: cookies are not scoped by port, so in the app's profile
// the session cookie of the app's loopback server would be sent to every other
// local web app too.
func (a *winApp) profilePath(external bool) string {
	if !external {
		return a.dataPath
	}

	if a.dataPath != "" {
		return a.dataPath + "-External"
	}

	return filepath.Join(os.TempDir(), a.opts.Title+"-External")
}

// showStatus replaces the page with a status page.
func (sw *shellWindow) showStatus(s pageStatus) error {
	sw.external.status++
	if err := sw.navigate(coreNavigateToString, statusPageHTML(darkMode(), s)); err != nil {
		sw.external.status--
		return err
	}
	return nil
}

func (c winControl) navigate(address string) error {
	return c.do(func(sw *shellWindow) error {
		u, err := url.Parse(address)
		if err != nil {
			return err
		}

		previous := *sw.external
		sw.external.base = *u
		sw.external.status = 0
		if err := sw.navigate(coreNavigate, address); err != nil {
			*sw.external = previous
			return err
		}
		return nil
	})
}

func (c winControl) showStatus(s pageStatus) error {
	return c.do(func(sw *shellWindow) error {
		return sw.showStatus(s)
	})
}
