package shell

/*
#import "shell_app_darwin.h"

typedef struct {
    ShellFrame bounds, work;
    double scale;
} ShellDisplay;

static size_t copyDisplays(ShellDisplay **result) {
    @autoreleasepool {
        NSArray<NSScreen *> *screens = NSScreen.screens;
        ShellDisplay *values = calloc(screens.count, sizeof(ShellDisplay));
        if (!values) return 0;
        NSUInteger i = 0;
        for (NSScreen *screen in screens) {
            values[i++] = (ShellDisplay){
                ShellScreenFrame(screen.frame), ShellScreenFrame(screen.visibleFrame),
                screen.backingScaleFactor
            };
        }
        *result = values;
        return screens.count;
    }
}

static bool isMainThread(void) { return NSThread.isMainThread; }

static ShellFrame cursorLocation(void) {
    @autoreleasepool {
        NSPoint p = NSEvent.mouseLocation;
        return ShellScreenFrame(NSMakeRect(p.x, p.y, 0, 0));
    }
}
*/
import "C"

import (
	"errors"
	"math"
	"unsafe"
)

// The queries also work before Run, when there is no queue to wait for.
// While AppKit is active they run on its thread, including from OnOpenURLs.
func readScreen(fn func() error) error {
	if running.Load() && !bool(C.isMainThread()) {
		return runOnMain(fn)
	}
	return fn()
}

func listDisplays() ([]Display, error) {
	var displays []Display
	err := readScreen(func() error {
		var values *C.ShellDisplay
		count := C.copyDisplays(&values)
		defer C.free(unsafe.Pointer(values))
		if count == 0 {
			return errors.New("shell: no displays found")
		}
		displays = make([]Display, count)
		for i, v := range unsafe.Slice(values, count) {
			displays[i] = Display{
				Bounds: fromMacFrame(v.bounds), WorkArea: fromMacFrame(v.work),
				Scale: float64(v.scale), Primary: i == 0,
			}
		}
		return nil
	})
	return displays, err
}

func cursorPoint() (Point, error) {
	var p Point
	err := readScreen(func() error {
		v := C.cursorLocation()
		p = Point{X: int(v.x), Y: int(v.y)}
		return nil
	})
	return p, err
}

func displayAt(p Point) (Display, error) {
	displays, err := listDisplays()
	if err != nil {
		return Display{}, err
	}
	return nearestDisplay(p, displays), nil
}

func nearestDisplay(p Point, displays []Display) Display {
	var nearest Display
	best := math.Inf(1)
	for _, d := range displays {
		r := d.Bounds
		x := max(r.X, min(p.X, r.X+r.Width-1))
		y := max(r.Y, min(p.Y, r.Y+r.Height-1))
		dx, dy := float64(p.X)-float64(x), float64(p.Y)-float64(y)
		if distance := dx*dx + dy*dy; distance < best {
			nearest, best = d, distance
		}
	}
	return nearest
}
