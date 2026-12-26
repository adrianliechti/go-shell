package shell

import (
	"net/url"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Like WebView2, SHStrDupW allocates with CoTaskMemAlloc. The getter's
// caller must free the returned string.
var testSHStrDup = windows.NewLazySystemDLL("shlwapi.dll").NewProc("SHStrDupW")

func testWebViewString(s string, out **uint16) uintptr {
	encoded, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return 0x80070057
	}
	hr, _, _ := testSHStrDup.Call(uintptr(unsafe.Pointer(encoded)), uintptr(unsafe.Pointer(out)))
	return hr
}

// A single WebView2 event with its add/remove pair and reference ownership.
type testEventSource struct {
	comObject
	handler *goObject
}

func newTestEventSource(slot int) *testEventSource {
	var table [128]uintptr
	table[slot] = windows.NewCallback(func(c *testEventSource, h *goObject, token *int64) uintptr {
		goAddRef(h)
		c.handler = h
		*token = 1<<40 + 303
		return sOK
	})
	table[slot+1] = windows.NewCallback(func(c *testEventSource, token uintptr) uintptr {
		if uint64(token) != 1<<40+303 || c.handler == nil {
			return 0x80070057
		}
		goRelease(c.handler)
		c.handler = nil
		return sOK
	})
	return &testEventSource{comObject: comObject{vtbl: &table}}
}

func (c *testEventSource) invoke(args *comObject) uintptr {
	return (*comObject)(unsafe.Pointer(c.handler)).call(3, uintptr(unsafe.Pointer(c)), uintptr(unsafe.Pointer(args)))
}

type testMessageArgs struct {
	comObject
	source, payload string
	read            bool
}

var testMessageArgsVtbl = [128]uintptr{
	3: windows.NewCallback(func(a *testMessageArgs, out **uint16) uintptr {
		return testWebViewString(a.source, out)
	}),
	4: windows.NewCallback(func(a *testMessageArgs, out **uint16) uintptr {
		a.read = true
		return testWebViewString(a.payload, out)
	}),
}

func TestWebMessagesOnlyFromAppOrigin(t *testing.T) {
	a := startWebViewTestApp(t)
	base, _ := url.Parse("http://127.0.0.1:8080/")
	core := newTestEventSource(34)
	var messages []webMessage
	stop, err := subscribeWebMessages(&core.comObject, base, func(msg webMessage) {
		messages = append(messages, msg)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	const payload = `{"shell":"tray-height","height":123}`
	for _, tc := range []struct {
		source, payload string
		read            bool
	}{
		{"http://127.0.0.1:9090/", payload, false},
		{"https://127.0.0.1:8080/", payload, false},
		{"https://example.org/", payload, false},
		{"about:blank", payload, false},
		{base.String(), "bad JSON", true},
		{base.String(), `{"height":42}`, true},
		{base.String(), `{"shell":"tray-height","height":"123"}`, true},
		{base.String() + "app", payload, true},
	} {
		args := &testMessageArgs{comObject: comObject{vtbl: &testMessageArgsVtbl}, source: tc.source, payload: tc.payload}
		if hr := core.invoke(&args.comObject); hr != sOK || args.read != tc.read {
			t.Errorf("message from %s: HRESULT %#x, payload read %t, want %t", tc.source, hr, args.read, tc.read)
		}
	}
	if len(messages) != 0 {
		t.Fatal("message handled inside the WebView2 callback")
	}
	a.drain()
	if len(messages) != 1 || messages[0] != (webMessage{Action: "tray-height", Height: 123}) {
		t.Fatalf("received messages %v", messages)
	}
}
