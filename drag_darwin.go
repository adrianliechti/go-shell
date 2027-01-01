package shell

/*
#include "shell_darwin.h"
*/
import "C"

import (
	"runtime/cgo"
	"strings"
	"unsafe"
)

type fileDrag struct {
	DragOptions
	ended chan bool // whether the files were taken
}

func dragFiles(opts DragOptions) (bool, error) {
	d := &fileDrag{opts, make(chan bool, 1)}
	err := runOnMain(func() error {
		names := C.CString(strings.Join(d.Names, "/")) // no name has one
		defer C.free(unsafe.Pointer(names))
		image := d.Image
		C.ShellDragFiles(names, unsafe.Pointer(unsafe.SliceData(image)), C.size_t(len(image)), C.uintptr_t(cgo.NewHandle(d)))
		return nil
	})
	if err != nil {
		return false, err
	}
	return <-d.ended, nil
}

func dragOf(ctx C.uintptr_t) *fileDrag { return cgo.Handle(ctx).Value().(*fileDrag) }

//export shellDragEnded
func shellDragEnded(ctx C.uintptr_t, taken C.bool) {
	dragOf(ctx).ended <- bool(taken)
}

// shellDragWrite returns what went wrong, for the caller to free, or NULL.
//
//export shellDragWrite
func shellDragWrite(ctx C.uintptr_t, n C.int, path *C.char) *C.char {
	if err := dragOf(ctx).Write(int(n), C.GoString(path)); err != nil {
		return C.CString(err.Error())
	}
	return nil
}

//export shellDragReleased
func shellDragReleased(ctx C.uintptr_t) { cgo.Handle(ctx).Delete() }
