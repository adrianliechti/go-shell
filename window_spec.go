package shell

import (
	"cmp"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// windowSpec is the part of WindowOptions that shapes one window: what the
// platform reads when it creates it. The zero value means the app's defaults.
type windowSpec struct {
	title      string
	path       string
	width      int
	height     int
	minWidth   int
	minHeight  int
	maxWidth   int
	maxHeight  int
	fixed      bool
	microphone bool

	keepInWorkArea   bool
	workAreaInsets   Insets
	noSavedPlacement bool

	hidden      bool
	frameless   bool
	transparent bool
	alwaysOnTop bool
	skipTaskbar bool
	noActivate  bool

	external bool
	loading  string

	// Filled in when resolving the window against the app's defaults.
	overlay bool
	sized   bool // an explicit size wins over the window we cascade from
}

func specOf(opts WindowOptions) windowSpec {
	return windowSpec{
		title:      opts.Title,
		path:       opts.Path,
		width:      opts.Width,
		height:     opts.Height,
		minWidth:   opts.MinWidth,
		minHeight:  opts.MinHeight,
		maxWidth:   opts.MaxWidth,
		maxHeight:  opts.MaxHeight,
		fixed:      opts.Fixed,
		microphone: opts.Microphone,

		keepInWorkArea:   opts.KeepInWorkArea,
		workAreaInsets:   opts.WorkAreaInsets,
		noSavedPlacement: opts.NoSavedPlacement,

		hidden:      opts.Hidden,
		frameless:   opts.Frameless,
		transparent: opts.Transparent,
		alwaysOnTop: opts.AlwaysOnTop,
		skipTaskbar: opts.SkipTaskbar,
		noActivate:  opts.NoActivate,

		external: opts.External,
		loading:  opts.Loading,
	}
}

// floating reports whether the window is one the app places itself.
func (s windowSpec) floating() bool {
	return s.hidden || s.frameless || s.transparent || s.alwaysOnTop || s.skipTaskbar || s.noActivate
}

func (s windowSpec) validate() error {
	if s.external {
		if s.path != "" {
			return errors.New("shell: External cannot be combined with Path: an external window shows another web app")
		}

		if s.microphone {
			return errors.New("shell: External cannot be combined with Microphone: an external web app gets no permissions")
		}
	} else if s.loading != "" {
		return errors.New("shell: Loading needs External")
	}

	if s.transparent && !s.frameless {
		return errors.New("shell: Transparent needs Frameless: a window with a frame is not transparent")
	}

	if s.path != "" {
		// An absolute path on the app's own origin, nothing that could name
		// another host or carry a query that bypasses Params.
		if !strings.HasPrefix(s.path, "/") || strings.HasPrefix(s.path, "//") || strings.ContainsAny(s.path, "?#\\") {
			return fmt.Errorf("shell: Path %q must be an absolute path such as /settings, without query or fragment", s.path)
		}

		if u, err := url.Parse(s.path); err != nil || u.Scheme != "" || u.Host != "" {
			return fmt.Errorf("shell: Path %q is not a valid path on the app's origin", s.path)
		}
	}

	for _, field := range []struct {
		name  string
		value int
	}{
		{"Width", s.width}, {"Height", s.height},
		{"MinWidth", s.minWidth}, {"MinHeight", s.minHeight},
		{"MaxWidth", s.maxWidth}, {"MaxHeight", s.maxHeight},
		{"WorkAreaInsets.Top", s.workAreaInsets.Top}, {"WorkAreaInsets.Bottom", s.workAreaInsets.Bottom},
		{"WorkAreaInsets.Left", s.workAreaInsets.Left}, {"WorkAreaInsets.Right", s.workAreaInsets.Right},
	} {
		if field.value < 0 {
			return fmt.Errorf("shell: %s must not be negative", field.name)
		}
	}

	return s.validateLimits()
}

// resolveSpec applies the app's defaults to a copy of this window's options.
func resolveSpec(app Options, s windowSpec) (windowSpec, error) {
	s.overlay = app.TitleBar.Overlay && !s.external
	s.microphone = (app.Microphone || s.microphone) && !s.external

	if s.fixed && s.overlay {
		return windowSpec{}, errors.New("shell: Fixed cannot be combined with TitleBar.Overlay")
	}
	if s.frameless && s.overlay {
		return windowSpec{}, errors.New("shell: Frameless cannot be combined with TitleBar.Overlay")
	}

	s.title = cmp.Or(s.title, app.Title)
	s.sized = s.width > 0 || s.height > 0
	s.width = cmp.Or(s.width, app.Width)
	s.height = cmp.Or(s.height, app.Height)
	s.minWidth = cmp.Or(s.minWidth, app.MinWidth)
	s.minHeight = cmp.Or(s.minHeight, app.MinHeight)
	return s, s.validateLimits()
}

// A window can inherit its minimum size while providing its own maximum.
func (s windowSpec) validateLimits() error {
	if s.maxWidth > 0 && s.minWidth > s.maxWidth {
		return errors.New("shell: MinWidth is larger than MaxWidth")
	}
	if s.maxHeight > 0 && s.minHeight > s.maxHeight {
		return errors.New("shell: MinHeight is larger than MaxHeight")
	}
	return nil
}

// windowAddress applies both the query and the path without passing the
// app's session token to an external window.
func windowAddress(start string, params map[string]string, hooks *windowHooks) (string, error) {
	spec := hooks.windowSpec()
	if spec.external {
		return "", nil
	}
	address, err := windowURL(start, params)
	if err != nil {
		return "", err
	}
	return withPath(address, spec.path)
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
