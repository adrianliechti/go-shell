package shell

import (
	"net/url"
	"unsafe"
)

// Slots and values from the WebView2 SDK (WebView2.h).
const (
	coreAddPermissionRequested = 23
	permissionGetKind          = 4
	permissionPutState         = 7
	permissionKindMicrophone   = 1
	permissionKindCamera       = 2
	permissionStateAllow       = 1
	permissionStateDeny        = 2
)

var iidPermissionRequested = comGUID{0x15e1c6a3, 0xc72a, 0x4df3, [8]byte{0x91, 0xd7, 0xd0, 0x97, 0xfb, 0xec, 0x6b, 0xfd}}

func subscribePermissions(core *comObject, base *url.URL, microphone bool) (func(), error) {
	return subscribeWebViewEvent(core, coreAddPermissionRequested, iidPermissionRequested, "PermissionRequested", func(args *comObject) uintptr {
		if base == nil {
			return args.call(permissionPutState, permissionStateDeny)
		}
		var kind uint32
		if hr := args.call(permissionGetKind, uintptr(unsafe.Pointer(&kind))); int32(hr) < 0 {
			return hr
		}
		if kind != permissionKindMicrophone && kind != permissionKindCamera {
			return 0
		}
		state := uintptr(permissionStateDeny)
		if kind == permissionKindMicrophone && microphone {
			if rawURL, hr := webViewString(args, eventGetURI); int32(hr) >= 0 && isAppNavigation(base, rawURL) {
				state = permissionStateAllow
			}
		}
		return args.call(permissionPutState, state)
	})
}
