package shell

// Point is a position in the same screen coordinates as Rect.
type Point struct {
	X, Y int
}

// Display is one monitor, in the same coordinates as Window.Bounds, so a
// window's rectangle can be compared with it directly.
type Display struct {
	// Bounds covers the whole display. WorkArea excludes space reserved for
	// the taskbar, menu bar or Dock.
	Bounds   Rect
	WorkArea Rect

	// Scale is the backing scale on macOS (typically 2 for Retina) or the
	// effective DPI divided by 96 on Windows (1.5 at 150%).
	Scale float64

	// Primary is the display that holds the origin of the screen space.
	Primary bool
}

// Displays lists the connected displays, the primary one included. It can be
// called from any goroutine, including before Run.
func Displays() ([]Display, error) {
	return listDisplays()
}

// CursorPosition is the pointer's position on the screen.
func CursorPosition() (Point, error) {
	return cursorPoint()
}

// DisplayAt is the display that holds p, or the one nearest to it when p lies
// on none.
func DisplayAt(p Point) (Display, error) {
	return displayAt(p)
}
