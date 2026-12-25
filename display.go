package shell

// Point is a position in screen pixels, in the space of Rect.
type Point struct {
	X, Y int
}

// Display is one monitor, in the same screen pixels as Window.Bounds, so a
// window's rectangle can be compared with it directly.
type Display struct {
	// Bounds is the whole display; WorkArea is what the taskbar leaves of it.
	Bounds   Rect
	WorkArea Rect

	// Scale is the display's DPI over 96: 1.5 for a display set to 150%. It is
	// 1 for a process that Windows does not treat as per-monitor DPI aware.
	Scale float64

	// Primary is the display that holds the origin of the screen space.
	Primary bool
}

// Displays lists the connected displays, the primary one included. It can be
// called from any goroutine, also before Run. Windows only: elsewhere it
// returns errors.ErrUnsupported.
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
