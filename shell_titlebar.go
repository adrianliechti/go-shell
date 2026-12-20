package shell

// TitleBarOptions controls native title-bar presentation.
type TitleBarOptions struct {
	// Overlay lets web content occupy the title-bar area and enables regions
	// marked with "--shell-window-drag: drag" to move the window.
	Overlay bool

	// Height is the height of the title-bar strip in logical pixels. It is
	// published through window.shell and as --shell-titlebar-height; zero
	// uses the platform title-bar height. Windows lays out its caption
	// controls in it. On macOS the traffic lights sit in the middle of the
	// title bar, which macOS makes the height nearer the strip's of two: the
	// plain title bar (about 32pt) or that of a compact toolbar (about 40pt,
	// as Safari's compact tabs), which the window then has, empty.
	Height int
}
