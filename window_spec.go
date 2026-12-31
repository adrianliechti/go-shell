package shell

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
)

// Both backends use a copy of the caller's options with the app defaults
// applied. Keep the original options on the hooks for the window callbacks.
type windowSpec struct {
	WindowOptions
	overlay    bool
	sized      bool   // an explicit size wins over the window we cascade from
	background uint32 // opaque 0xFFRRGGBB, or zero for the platform default
}

func parseBackground(s string) (uint32, error) {
	if s == "" {
		return 0, nil
	}
	if len(s) == 7 && s[0] == '#' {
		if rgb, err := strconv.ParseUint(s[1:], 16, 24); err == nil {
			return 0xff000000 | uint32(rgb), nil
		}
	}
	return 0, errors.New("shell: BackgroundColor must be #RRGGBB")
}

// floating reports whether the window is one the app places itself.
func (s WindowOptions) floating() bool {
	return s.Hidden || s.Frameless || s.Transparent || s.AlwaysOnTop || s.SkipTaskbar || s.NoActivate
}

func (s WindowOptions) validate() error {
	if s.External {
		if s.Path != "" || len(s.Params) != 0 || s.Renderer != nil || s.Microphone {
			return errors.New("shell: External cannot be combined with Path, Params, Renderer or Microphone")
		}
	} else if s.Loading != "" {
		return errors.New("shell: Loading needs External")
	}

	if s.Transparent && !s.Frameless {
		return errors.New("shell: Transparent needs Frameless: a window with a frame is not transparent")
	}

	if s.Path != "" {
		// An absolute path on the app's own origin, nothing that could name
		// another host or carry a query that bypasses Params.
		if !strings.HasPrefix(s.Path, "/") || strings.HasPrefix(s.Path, "//") || strings.ContainsAny(s.Path, "?#\\") {
			return fmt.Errorf("shell: Path %q must be an absolute path such as /settings, without query or fragment", s.Path)
		}

		if u, err := url.Parse(s.Path); err != nil || u.Scheme != "" || u.Host != "" {
			return fmt.Errorf("shell: Path %q is not a valid path on the app's origin", s.Path)
		}
	}

	if p := s.Position; p != nil {
		if err := (Rect{X: p.X, Y: p.Y, Width: 1, Height: 1}).validate(); err != nil {
			return err
		}
	}

	return s.validateLimits()
}

// resolveSpec applies the app's defaults to a copy of this window's options.
func resolveSpec(app Options, opts WindowOptions) (windowSpec, error) {
	s := windowSpec{WindowOptions: opts}
	s.overlay = app.TitleBar.Overlay && !s.External
	s.Microphone = (app.Microphone || s.Microphone) && !s.External

	if s.Fixed && s.overlay {
		return windowSpec{}, errors.New("shell: Fixed cannot be combined with TitleBar.Overlay")
	}
	if s.Frameless && s.overlay {
		return windowSpec{}, errors.New("shell: Frameless cannot be combined with TitleBar.Overlay")
	}

	s.Title = cmp.Or(s.Title, app.Title)
	if !s.External {
		s.BackgroundColor = cmp.Or(s.BackgroundColor, app.BackgroundColor)
	}
	background, err := parseBackground(s.BackgroundColor)
	if err != nil {
		return windowSpec{}, err
	}
	if !s.Transparent {
		s.background = background
	}
	s.sized = s.Width > 0 || s.Height > 0
	s.Width = cmp.Or(s.Width, app.Width)
	s.Height = cmp.Or(s.Height, app.Height)
	s.MinWidth = cmp.Or(s.MinWidth, app.MinWidth)
	s.MinHeight = cmp.Or(s.MinHeight, app.MinHeight)
	return s, s.validateLimits()
}

// A window can inherit its minimum size while providing its own maximum.
func (s WindowOptions) validateLimits() error {
	for _, field := range []struct {
		name  string
		value int
	}{
		{"Width", s.Width}, {"Height", s.Height},
		{"MinWidth", s.MinWidth}, {"MinHeight", s.MinHeight},
		{"MaxWidth", s.MaxWidth}, {"MaxHeight", s.MaxHeight},
		{"WorkAreaInsets.Top", s.WorkAreaInsets.Top}, {"WorkAreaInsets.Bottom", s.WorkAreaInsets.Bottom},
		{"WorkAreaInsets.Left", s.WorkAreaInsets.Left}, {"WorkAreaInsets.Right", s.WorkAreaInsets.Right},
	} {
		if field.value < 0 || field.value > math.MaxInt32 {
			return fmt.Errorf("shell: %s must be between 0 and %d", field.name, math.MaxInt32)
		}
	}

	if s.MaxWidth > 0 && s.MinWidth > s.MaxWidth {
		return errors.New("shell: MinWidth is larger than MaxWidth")
	}
	if s.MaxHeight > 0 && s.MinHeight > s.MaxHeight {
		return errors.New("shell: MinHeight is larger than MaxHeight")
	}
	return nil
}

// Apply both the query and the path without passing the app's session
// token to an external window.
func (s WindowOptions) address(start string) (string, error) {
	if s.External {
		return "", nil
	}
	address, err := windowURL(start, s.Params)
	if err != nil {
		return "", err
	}
	return withPath(address, s.Path)
}

// withPath replaces the path of address, keeping its query.
func withPath(address, path string) (string, error) {
	if path == "" {
		return address, nil
	}

	u, err := url.Parse(address)

	if err != nil {
		return "", err
	}

	target, err := url.Parse(path)
	if err != nil {
		return "", err
	}
	u.Path, u.RawPath = target.Path, target.RawPath
	return u.String(), nil
}

// windowURL adds params to the query of the start address.
func windowURL(start string, params map[string]string) (string, error) {
	if len(params) == 0 {
		return start, nil
	}
	if _, reserved := params[tokenParam]; reserved {
		return "", fmt.Errorf("shell: %s is reserved", tokenParam)
	}

	u, err := url.Parse(start)

	if err != nil {
		return "", err
	}

	// Keep existing fields verbatim, including values with literal semicolons
	// and repeated keys. Decode only the keys we need to compare.
	var fields []string
	if u.RawQuery != "" {
		for field := range strings.SplitSeq(u.RawQuery, "&") {
			rawKey, _, _ := strings.Cut(field, "=")
			key, err := url.QueryUnescape(rawKey)
			if _, replaced := params[key]; err != nil || !replaced {
				fields = append(fields, field)
			}
		}
	}

	added := url.Values{}
	for key, value := range params {
		added.Set(key, value)
	}

	u.RawQuery = strings.Join(append(fields, added.Encode()), "&")
	return u.String(), nil
}
