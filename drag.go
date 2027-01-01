package shell

import (
	"errors"
	"io/fs"
	"strings"
)

// DragOptions describes files that the user drags to another app. They do not
// have to exist yet.
type DragOptions struct {
	// Names of the files, with an extension that tells their type. The other
	// app may change a name that it has already.
	Names []string

	// Image is a small PNG or JPEG to show at the pointer. Without one it is
	// the icon of the first file's type.
	Image []byte

	// Write creates the nth file at path, where the other app wants it. It is
	// called after the drop, for up to four files at once and also after
	// DragFiles has returned, and may take a while.
	Write func(n int, path string) error
}

// DragFiles begins a drag at the mouse pointer and waits until the user lets
// go. It reports whether another app took the files. The app itself never
// does.
//
// Call it off the main goroutine while Run is active, when the page reports a
// dragstart that it has canceled. If the mouse button is up by then, nothing
// is dragged. Only macOS supports it. Other platforms return
// [errors.ErrUnsupported].
func DragFiles(opts DragOptions) (bool, error) {
	if err := opts.validate(); err != nil {
		return false, err
	}
	if err := beginDialog(); err != nil {
		return false, err
	}
	defer dialogMu.Unlock()
	return dragFiles(opts)
}

func (o DragOptions) validate() error {
	if len(o.Names) == 0 || o.Write == nil {
		return errors.New("shell: a drag needs Names and Write")
	}
	for _, name := range o.Names {
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "/\x00") {
			return errors.New("shell: a dragged file needs a plain file name")
		}
	}
	return nil
}
