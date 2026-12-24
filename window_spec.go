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

	for name, v := range map[string]int{"Width": s.width, "Height": s.height, "MinWidth": s.minWidth, "MinHeight": s.minHeight, "MaxWidth": s.maxWidth, "MaxHeight": s.maxHeight, "WorkAreaInsets.Top": s.workAreaInsets.Top, "WorkAreaInsets.Right": s.workAreaInsets.Right, "WorkAreaInsets.Bottom": s.workAreaInsets.Bottom, "WorkAreaInsets.Left": s.workAreaInsets.Left} {
		if v < 0 {
			return fmt.Errorf("shell: %s must not be negative", name)
		}
	}

	if s.maxWidth > 0 && s.minWidth > s.maxWidth {
		return errors.New("shell: MinWidth is larger than MaxWidth")
	}

	if s.maxHeight > 0 && s.minHeight > s.maxHeight {
		return errors.New("shell: MinHeight is larger than MaxHeight")
	}

	return nil
}

// resolvedSpec is what one window is created with: its own options over the
// app's.
type resolvedSpec struct {
	title      string
	width      int
	height     int
	minWidth   int
	minHeight  int
	maxWidth   int
	maxHeight  int
	overlay    bool
	fixed      bool
	microphone bool

	// sized is set when the window itself asked for a width or height, which
	// then wins over the size of the window it opens next to.
	sized bool

	keepInWorkArea   bool
	workAreaInsets   Insets
	noSavedPlacement bool

	hidden      bool
	frameless   bool
	transparent bool
	alwaysOnTop bool
	skipTaskbar bool
	noActivate  bool

	// external windows show another web app; see WindowOptions.External.
	external bool
	loading  string
}

// resolveSpec lays a window's options over the app's. The microphone is
// granted when either asks for it, so a window can add it but never take
// away what the app granted.
func resolveSpec(app Options, s windowSpec) (resolvedSpec, error) {
	// An external window has no title bar overlay: it is not the app's page.
	if s.external {
		app.TitleBar.Overlay = false
	}

	if s.fixed && app.TitleBar.Overlay {
		return resolvedSpec{}, errors.New("shell: Fixed cannot be combined with TitleBar.Overlay, whose caption buttons resize the window")
	}

	if s.frameless && app.TitleBar.Overlay {
		return resolvedSpec{}, errors.New("shell: Frameless cannot be combined with TitleBar.Overlay, which draws the window's caption buttons")
	}

	return resolvedSpec{
		title:      cmp.Or(s.title, app.Title),
		width:      cmp.Or(s.width, app.Width),
		height:     cmp.Or(s.height, app.Height),
		minWidth:   cmp.Or(s.minWidth, app.MinWidth),
		minHeight:  cmp.Or(s.minHeight, app.MinHeight),
		maxWidth:   s.maxWidth,
		maxHeight:  s.maxHeight,
		overlay:    app.TitleBar.Overlay,
		fixed:      s.fixed,
		microphone: app.Microphone || s.microphone,
		sized:      s.width > 0 || s.height > 0,

		keepInWorkArea:   s.keepInWorkArea,
		workAreaInsets:   s.workAreaInsets,
		noSavedPlacement: s.noSavedPlacement,

		hidden:      s.hidden,
		frameless:   s.frameless,
		transparent: s.transparent,
		alwaysOnTop: s.alwaysOnTop,
		skipTaskbar: s.skipTaskbar,
		noActivate:  s.noActivate,

		external: s.external,
		loading:  s.loading,
	}, nil
}

// floating reports whether the window is one the app places itself.
func (s resolvedSpec) floating() bool {
	return windowSpec{hidden: s.hidden, frameless: s.frameless, transparent: s.transparent, alwaysOnTop: s.alwaysOnTop, skipTaskbar: s.skipTaskbar, noActivate: s.noActivate}.floating()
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

	u.Path = path
	u.RawPath = ""
	return u.String(), nil
}
