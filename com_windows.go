package shell

import (
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ole32                = windows.NewLazySystemDLL("ole32.dll")
	procCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	procCoUninitialize   = ole32.NewProc("CoUninitialize")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procCoTaskMemFree    = ole32.NewProc("CoTaskMemFree")
)

type comGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var iidIUnknown = comGUID{0, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}

const (
	coinitApartmentThreaded = 0x2
	clsctxInprocServer      = 0x1

	comRelease   = 2
	sOK          = 0
	eNoInterface = 0x80004002
	ePointer     = 0x80004003
	eFail        = 0x80004005
	eNotImpl     = 0x80004001
)

// comObject is a COM interface pointer: its vtable, seen as an array long
// enough for the interfaces called (IMFMediaEngineEx has 80 methods).
type comObject struct {
	vtbl *[128]uintptr
}

//go:uintptrescapes
func (o *comObject) call(slot int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(o.vtbl[slot], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return r
}

// query returns an owned reference, or nil for an unsupported interface.
func (o *comObject) query(iid *comGUID) *comObject {
	var out *comObject
	if hr := o.call(0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out))); int32(hr) < 0 {
		return nil
	}
	return out
}

func release(o *comObject) {
	if o != nil {
		o.call(comRelease)
	}
}

func addRef(o *comObject) *comObject {
	if o != nil {
		o.call(1)
	}
	return o
}

// goObject is a COM object implemented in Go. Its first word is its
// vtable, whose callbacks receive the object as their first argument.
// COM references are invisible to the Go GC: objects stay rooted (live)
// while referenced.
type goObject struct {
	vtbl *uintptr
	refs atomic.Int32
	iids []comGUID
	impl any
}

var (
	goObjectsMu sync.Mutex
	goObjects   = map[*goObject]struct{}{}
)

func newGoObject(vtbl *uintptr, impl any, iids ...comGUID) *goObject {
	o := &goObject{vtbl: vtbl, iids: iids, impl: impl}
	o.refs.Store(1)
	goObjectsMu.Lock()
	goObjects[o] = struct{}{}
	goObjectsMu.Unlock()
	return o
}

func goQueryInterface(o *goObject, iid *comGUID, out *unsafe.Pointer) uintptr {
	if out == nil {
		return ePointer
	}
	*out = nil
	if iid == nil {
		return eNoInterface
	}
	ok := *iid == iidIUnknown
	for _, i := range o.iids {
		ok = ok || *iid == i
	}
	if !ok {
		return eNoInterface
	}
	o.refs.Add(1)
	*out = unsafe.Pointer(o)
	return sOK
}

func goAddRef(o *goObject) uintptr { return uintptr(o.refs.Add(1)) }

func goRelease(o *goObject) uintptr {
	refs := o.refs.Add(-1)
	if refs == 0 {
		goObjectsMu.Lock()
		delete(goObjects, o)
		goObjectsMu.Unlock()
	}
	return uintptr(max(refs, 0))
}

// vtable builds a vtable: IUnknown's methods, then methods.
func vtable(methods ...any) *uintptr {
	t := make([]uintptr, 3+len(methods))
	t[0] = windows.NewCallback(goQueryInterface)
	t[1] = windows.NewCallback(goAddRef)
	t[2] = windows.NewCallback(goRelease)
	for i, m := range methods {
		t[3+i] = windows.NewCallback(m)
	}
	return callbackTable(t)
}

func boolArg(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}
