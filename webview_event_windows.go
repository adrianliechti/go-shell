package shell

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// WebView2 event handlers all have the same Invoke(sender, args) signature.
var webViewEventVtbl = vtable(func(h *goObject, _ *comObject, args *comObject) uintptr {
	return h.impl.(func(*comObject) uintptr)(args)
})

// The remove method immediately follows the corresponding add method in
// the WebView2 vtable. The native subscription owns a reference until then.
func subscribeWebViewEvent(core *comObject, slot int, iid comGUID, name string, invoke func(*comObject) uintptr) (func(), error) {
	handler := newGoObject(webViewEventVtbl, invoke, iid)
	defer goRelease(handler)
	var token int64
	if hr := core.call(slot, uintptr(unsafe.Pointer(handler)), uintptr(unsafe.Pointer(&token))); int32(hr) < 0 {
		return nil, fmt.Errorf("subscribe %s: HRESULT %#x", name, uint32(hr))
	}
	return func() { core.call(slot+1, uintptr(token)) }, nil
}

// String getters return memory owned by the caller, allocated with CoTaskMemAlloc.
func webViewString(obj *comObject, slot int) (string, uintptr) {
	var raw *uint16
	hr := obj.call(slot, uintptr(unsafe.Pointer(&raw)))
	if int32(hr) < 0 {
		return "", hr
	}
	if raw == nil {
		return "", eFail
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(raw))
	return windows.UTF16PtrToString(raw), sOK
}
