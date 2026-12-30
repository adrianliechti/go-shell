package shell

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestPresentResyncsWebViewWithoutSizeChange(t *testing.T) {
	a := startWebViewTestApp(t)
	sw, err := a.newHost(windowSpec{WindowOptions: WindowOptions{Title: "test", Width: 320, Height: 240}}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer sw.close()
	sw.cloak()
	sw.present(false)

	// An already visible host won't get another WM_SHOWWINDOW or WM_SIZE.
	// Its controller still needs to be brought up to date by Show.
	var sized, visible bool
	vtbl := testControllerVtbl
	vtbl[controllerPutBounds] = windows.NewCallback(func(_, _ uintptr) uintptr {
		sized = true
		return sOK
	})
	vtbl[controllerPutIsVisible] = windows.NewCallback(func(_, value uintptr) uintptr {
		visible = value != 0
		return sOK
	})
	sw.controller = &comObject{vtbl: &vtbl}
	defer func() { sw.controller = nil }()
	sw.present(false)
	if !sized || !visible {
		t.Fatalf("present: bounds updated = %v, visible = %v", sized, visible)
	}
}

func TestWindowsBackground(t *testing.T) {
	sw := shellWindow{background: windowBackground(0xff123456)}
	if sw.background != 0x563412 || sw.webViewBackground() != 0x563412ff {
		t.Fatalf("COLORREF = %#x, COREWEBVIEW2_COLOR = %#x", sw.background, sw.webViewBackground())
	}
	sw.transparent = true
	if sw.webViewBackground() != 0 {
		t.Fatal("transparent window has an opaque WebView2")
	}
	if got, _, _ := procGetSysColor.Call(5); windowBackground(0) != got {
		t.Fatal("default window background does not match COLOR_WINDOW")
	}
}

func TestCloseWhileEmbedding(t *testing.T) {
	a := startWebViewTestApp(t)
	sw, err := a.newHost(windowSpec{WindowOptions: WindowOptions{Title: "test", Width: 320, Height: 240}}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer sw.close()
	shellWindowProc(sw.hwnd, wmClose, 0, 0)
	if !sw.closeRequested || sw.closed {
		t.Fatal("closing during startup must defer destruction until the completion callback")
	}
	sw.close()
	if !sw.closed || lookupShellWindow(sw.hwnd) != nil {
		t.Fatal("native window outlived teardown")
	}
}

func TestShowTargetSkipsAuxiliaryWindows(t *testing.T) {
	aux := &shellWindow{auxiliary: true}
	app := winApp{active: aux, windows: []*shellWindow{aux}}
	if app.showTarget() != nil {
		t.Fatal("ShowWindow should create the first main window")
	}
	main := &shellWindow{}
	app.windows = append(app.windows, main, &shellWindow{auxiliary: true})
	if app.showTarget() != main || app.frontWindow() != aux {
		t.Fatal("ShowWindow should target the main window without redirecting other actions")
	}
	main.closed = true
	if app.showTarget() != nil {
		t.Fatal("closed window still targeted")
	}
}

func TestCascadeRect(t *testing.T) {
	work := rect{0, 0, 1920, 1032}

	tests := []struct {
		name  string
		front rect
		want  rect
	}{
		{"offset", rect{100, 100, 1100, 800}, rect{140, 140, 1140, 840}},
		{"wraps at the bottom", rect{100, 300, 1100, 1020}, rect{0, 0, 1000, 720}},
		{"wraps at the right", rect{900, 100, 1900, 800}, rect{0, 0, 1000, 700}},
		{"larger than the work area", rect{-8, -8, 2000, 1100}, rect{0, 0, 1920, 1032}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cascadeRect(tt.front, work, 40); got != tt.want {
				t.Fatalf("cascadeRect = %+v, want %+v", got, tt.want)
			}
		})
	}
}
