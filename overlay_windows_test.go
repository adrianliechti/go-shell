//go:build windows

package shell

import "testing"

func TestOverlayFollowsTitleBarBackground(t *testing.T) {
	a := startWebViewTestApp(t)
	sw, err := a.newHost(windowSpec{WindowOptions: WindowOptions{Width: 480, Height: 300}, overlay: true}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer sw.close()
	if err := sw.installOverlay(0xff101010); err != nil {
		t.Fatal(err)
	}
	buttons := lookupFrame(sw.hwnd).controls
	for _, tc := range []struct {
		color      string
		background uintptr
		glyph      uintptr
	}{
		{"#e8e8e6", 0xe6e8e8, colorLightForeground},
		{"invalid", 0xe6e8e8, colorLightForeground},
		{"", 0xe6e8e8, colorLightForeground},
		{"#101010", 0x101010, colorDarkForeground},
	} {
		sw.handleWebMessage(webMessage{Action: "titlebar-background", Color: tc.color})
		if bg, fg, _, _ := buttons.colors(); bg != tc.background || fg != tc.glyph {
			t.Errorf("after %q: background %#x, glyph %#x", tc.color, bg, fg)
		}
	}
}

func TestOverlayUsesWindowBackground(t *testing.T) {
	for _, tc := range []struct {
		dark              bool
		color             uint32
		background, glyph uintptr
	}{
		{false, 0, colorLightBackground, colorLightForeground},
		{true, 0, colorDarkBackground, colorDarkForeground},
		{false, 0xff123456, 0x563412, colorDarkForeground},
		{true, 0xffeeeeee, 0xeeeeee, colorLightForeground},
	} {
		o := overlay{dark: tc.dark, background: tc.color}
		if bg, fg, _, _ := o.colors(); bg != tc.background || fg != tc.glyph {
			t.Errorf("overlay for %#x, dark %t: background %#x, glyph %#x", tc.color, tc.dark, bg, fg)
		}
	}
}

func TestOverlayButtonRects(t *testing.T) {
	o := &overlay{
		buttons: []button{buttonMinimize, buttonMaximize, buttonClose},
		height:  40,
		dpi:     96,
	}

	tests := []struct {
		button button
		left   int32
		right  int32
	}{
		{buttonMinimize, 0, 46},
		{buttonMaximize, 46, 92},
		{buttonClose, 92, 138},
	}

	for _, test := range tests {
		r, ok := o.rectOf(test.button)

		if !ok {
			t.Fatalf("rectOf(%v) returned no rectangle", test.button)
		}

		if r.Left != test.left || r.Right != test.right || r.Top != 0 || r.Bottom != 40 {
			t.Fatalf("rectOf(%v) = %+v", test.button, r)
		}
	}
}

func TestOverlayControlWidthScales(t *testing.T) {
	o := &overlay{
		buttons: []button{buttonMinimize, buttonMaximize, buttonClose},
		dpi:     144,
	}

	if got, want := o.width(), int32(207); got != want {
		t.Fatalf("control width = %d, want %d", got, want)
	}
}

func TestOverlayButtonRectsScale(t *testing.T) {
	o := &overlay{
		buttons: []button{buttonMinimize, buttonMaximize, buttonClose},
		height:  60,
		dpi:     144,
	}

	tests := []struct {
		button button
		left   int32
		right  int32
	}{
		{buttonMinimize, 0, 69},
		{buttonMaximize, 69, 138},
		{buttonClose, 138, 207},
	}

	for _, test := range tests {
		r, ok := o.rectOf(test.button)
		if !ok {
			t.Fatalf("rectOf(%v) returned no rectangle", test.button)
		}

		if r.Left != test.left || r.Right != test.right || r.Top != 0 || r.Bottom != 60 {
			t.Errorf("rectOf(%v) = %+v", test.button, r)
		}
	}
}
