package shell

import (
	"errors"
	"fmt"
	"html"
	"net/url"
	"strings"
)

// pageStatus is a status page: a spinner while something starts, or an error.
type pageStatus struct {
	heading string // the error's title, or the label of the spinner for a screen reader
	message string
	failed  bool
}

// validateExternalURL accepts the address of a web app an external window may
// show: http or https, with a host and without credentials.
func validateExternalURL(raw string) (*url.URL, error) {
	if len(raw) > 2048 {
		return nil, errors.New("shell: the address is longer than 2048 characters")
	}

	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("shell: invalid address: %w", err)
	}

	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("shell: %q is not an http or https address", raw)
	}

	if u.Hostname() == "" {
		return nil, fmt.Errorf("shell: %q has no host", raw)
	}

	if u.User != nil {
		return nil, errors.New("shell: the address must not carry credentials")
	}

	return u, nil
}

// statusPageHTML renders a status page in the colors of the light or dark theme.
func statusPageHTML(dark bool, s pageStatus) string {
	pick := func(darkValue, lightValue string) string {
		if dark {
			return darkValue
		}

		return lightValue
	}

	background := pick("#181818", "#ffffff")
	foreground := pick("#f5f5f5", "#171717")
	muted := pick("rgba(255, 255, 255, .62)", "rgba(23, 23, 23, .62)")
	track := pick("rgba(255, 255, 255, .16)", "rgba(23, 23, 23, .14)")
	accent := pick("#60a5fa", "#283c83")
	heading := foreground

	if s.failed {
		accent, heading = "#ef4444", "#ef4444"
	}

	var content string

	if s.failed {
		content = fmt.Sprintf(`<main><h1>%s</h1><p>%s</p></main>`, html.EscapeString(s.heading), html.EscapeString(s.message))
	} else {
		label := strings.TrimSpace(s.heading + ". " + s.message)
		label = strings.Trim(label, ". ")
		content = fmt.Sprintf(`<main role="status" aria-label="%s"><span class="spinner" aria-hidden="true"></span></main>`, html.EscapeString(label))
	}

	scheme := pick("dark", "light")

	return fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s</title>
<style>
:root { color-scheme: %s; font-family: "Segoe UI", system-ui, sans-serif; }
* { box-sizing: border-box; }
body { margin: 0; min-height: 100vh; display: grid; place-items: center; background: %s; color: %s; }
main { width: min(360px, calc(100vw - 48px)); text-align: center; }
.spinner { display: inline-block; width: 24px; height: 24px; border: 2px solid %s; border-top-color: %s; border-radius: 50%%; animation: spin .8s linear infinite; }
h1 { margin: 0; color: %s; font-size: 22px; font-weight: 600; letter-spacing: 0; }
p { margin: 8px 0 0; overflow-wrap: anywhere; color: %s; font-size: 13px; line-height: 1.5; }
@media (prefers-reduced-motion: reduce) { .spinner { animation-duration: 1.8s; } }
@keyframes spin { to { transform: rotate(360deg); } }
</style>
</head>
<body>
%s
</body>
</html>`, html.EscapeString(s.heading), scheme, background, foreground, track, accent, heading, muted, content)
}
