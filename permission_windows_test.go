package shell

import (
	"net/url"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

type testPermissionArgs struct {
	comObject
	uri   string
	kind  uint32
	state uint32
}

var testPermissionArgsVtbl = [128]uintptr{
	3: windows.NewCallback(func(a *testPermissionArgs, out **uint16) uintptr {
		return testWebViewString(a.uri, out)
	}),
	4: windows.NewCallback(func(a *testPermissionArgs, kind *uint32) uintptr {
		*kind = a.kind
		return 0
	}),
	7: windows.NewCallback(func(a *testPermissionArgs, state uintptr) uintptr {
		a.state = uint32(state)
		return 0
	}),
}

func TestPermissionPolicy(t *testing.T) {
	base, _ := url.Parse("http://127.0.0.1:8080/?shell_token=secret")
	const geolocation = 3
	for _, test := range []struct {
		name       string
		microphone bool
		uri        string
		kind       uint32
		state      uint32
	}{
		{"microphone not enabled", false, "http://127.0.0.1:8080/", permissionKindMicrophone, permissionStateDeny},
		{"microphone for the app", true, "http://127.0.0.1:8080/chat", permissionKindMicrophone, permissionStateAllow},
		{"microphone for another origin", true, "https://example.com/", permissionKindMicrophone, permissionStateDeny},
		{"microphone for another port", true, "http://127.0.0.1:9090/", permissionKindMicrophone, permissionStateDeny},
		{"camera", true, "http://127.0.0.1:8080/", permissionKindCamera, permissionStateDeny},
		{"other permissions keep the default", true, "http://127.0.0.1:8080/", geolocation, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			core := newTestEventSource(23)
			stop, err := subscribePermissions(&core.comObject, base, test.microphone)
			if err != nil {
				t.Fatal(err)
			}
			args := &testPermissionArgs{comObject: comObject{vtbl: &testPermissionArgsVtbl}, uri: test.uri, kind: test.kind}
			runtime.GC() // COM's reference must keep the Go handler alive.
			if hr := (*comObject)(unsafe.Pointer(core.handler)).call(3, uintptr(unsafe.Pointer(core)), uintptr(unsafe.Pointer(args))); hr != 0 {
				t.Fatalf("Invoke: HRESULT %#x", hr)
			}
			if args.state != test.state {
				t.Errorf("state = %d, want %d", args.state, test.state)
			}
			stop()
			if core.handler != nil {
				t.Fatal("native handler was not removed")
			}
		})
	}
}

func TestExternalWindowDeniesAllPermissions(t *testing.T) {
	core := newTestEventSource(23)
	stop, err := subscribePermissions(&core.comObject, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	for _, kind := range []uint32{permissionKindMicrophone, permissionKindCamera, 3, 6, 999} {
		args := &testPermissionArgs{comObject: comObject{vtbl: &testPermissionArgsVtbl}, uri: "https://example.com/", kind: kind}
		if hr := core.invoke(&args.comObject); hr != sOK || args.state != permissionStateDeny {
			t.Errorf("permission %d: HRESULT %#x, state %d, want deny", kind, hr, args.state)
		}
	}
}
