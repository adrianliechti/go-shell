package shell

import (
	"image"
	"image/color"
	"testing"
	"time"
)

func TestPopoverRect(t *testing.T) {
	monitor := rect{0, 0, 1920, 1080}

	tests := []struct {
		name string
		icon rect
		work rect
		want rect
	}{
		{
			name: "bottom taskbar, icon near the corner",
			icon: rect{1840, 1040, 1864, 1064},
			work: rect{0, 0, 1920, 1032},
			// Centered on the icon would overflow; kept 12px inside.
			want: rect{1548, 540, 1908, 1020},
		},
		{
			name: "bottom taskbar, icon in the middle",
			icon: rect{948, 1040, 972, 1064},
			work: rect{0, 0, 1920, 1032},
			want: rect{780, 540, 1140, 1020},
		},
		{
			name: "top taskbar",
			icon: rect{1840, 16, 1864, 40},
			work: rect{0, 48, 1920, 1080},
			want: rect{1548, 60, 1908, 540},
		},
		{
			name: "left taskbar",
			icon: rect{12, 900, 36, 924},
			work: rect{48, 0, 1920, 1080},
			want: rect{60, 588, 420, 1068},
		},
		{
			name: "right taskbar",
			icon: rect{1884, 300, 1908, 324},
			work: rect{0, 0, 1872, 1080},
			want: rect{1500, 72, 1860, 552},
		},
		{
			name: "auto-hidden bottom taskbar",
			icon: rect{1840, 1050, 1864, 1074},
			work: monitor,
			want: rect{1548, 558, 1908, 1038},
		},
		{
			name: "overflow flyout above a bottom taskbar",
			icon: rect{1700, 900, 1724, 924},
			work: rect{0, 0, 1920, 1032},
			want: rect{1532, 408, 1892, 888},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := popoverRect(tt.icon, tt.work, monitor, 360, 480, 12)
			if got != tt.want {
				t.Fatalf("popoverRect = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// A popover that follows its page's height keeps the edge next to the
// taskbar in place.
func TestPopoverRectKeepsTaskbarEdge(t *testing.T) {
	monitor := rect{0, 0, 1920, 1080}

	bottom := rect{0, 0, 1920, 1032}
	icon := rect{1840, 1040, 1864, 1064}
	tall := popoverRect(icon, bottom, monitor, 360, 480, 12)
	short := popoverRect(icon, bottom, monitor, 360, 200, 12)
	if tall.Bottom != short.Bottom || short.Bottom-short.Top != 200 {
		t.Fatalf("bottom taskbar: %+v then %+v", tall, short)
	}

	top := rect{0, 48, 1920, 1080}
	icon = rect{1840, 16, 1864, 40}
	tall = popoverRect(icon, top, monitor, 360, 480, 12)
	short = popoverRect(icon, top, monitor, 360, 200, 12)
	if tall.Top != short.Top || short.Bottom-short.Top != 200 {
		t.Fatalf("top taskbar: %+v then %+v", tall, short)
	}
}

func TestPopoverRectLargerThanWorkArea(t *testing.T) {
	monitor := rect{0, 0, 800, 600}
	work := rect{0, 0, 800, 560}

	got := popoverRect(rect{760, 570, 784, 594}, work, monitor, 360, 700, 12)
	if got.Top != 12 || got.Bottom-got.Top != 700 {
		t.Fatalf("popoverRect = %+v, want it pinned to the top of the work area", got)
	}
}

func TestTrayClickBeforePopoverReady(t *testing.T) {
	a := &winApp{opts: Options{Tray: &TrayOptions{}}}
	a.trayClick(false)
	if !a.popoverPending {
		t.Fatal("first click during startup was lost")
	}
	a.trayClick(false)
	if a.popoverPending {
		t.Fatal("second click did not cancel a pending popover")
	}
	a.trayClick(false)
	a.hidePopover()
	if a.popoverPending {
		t.Fatal("opening another window left a pending popover")
	}
}

func TestPopoverToggle(t *testing.T) {
	long := time.Hour

	tests := []struct {
		name                    string
		visible                 bool
		sinceShown, sinceHidden time.Duration
		want                    popoverAction
	}{
		{"closed opens", false, long, long, popoverShow},
		{"open closes", true, long, long, popoverHide},
		// The click that dismissed it by deactivation arrives just after.
		{"just dismissed stays closed", false, long, 50 * time.Millisecond, popoverNone},
		// A repeated keyboard selection.
		{"just opened stays open", true, 50 * time.Millisecond, long, popoverNone},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := popoverToggle(tt.visible, tt.sinceShown, tt.sinceHidden); got != tt.want {
				t.Fatalf("popoverToggle = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTintPaintsTheTemplateForTheTaskbar(t *testing.T) {
	pixels := []byte{10, 20, 30, 200, 0, 0, 0, 0}

	tint(pixels, false)
	if want := []byte{255, 255, 255, 200, 255, 255, 255, 0}; string(pixels) != string(want) {
		t.Fatalf("dark taskbar = %v, want %v", pixels, want)
	}

	tint(pixels, true)
	if want := []byte{0, 0, 0, 200, 0, 0, 0, 0}; string(pixels) != string(want) {
		t.Fatalf("light taskbar = %v, want %v", pixels, want)
	}
}

func TestIconPixels(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 255})
	img.SetNRGBA(1, 0, color.NRGBA{R: 255, A: 255})
	// Transparent pixels average in as transparent, not as black.
	img.SetNRGBA(0, 1, color.NRGBA{})
	img.SetNRGBA(1, 1, color.NRGBA{})

	got := iconPixels(img, 1)
	want := []byte{0, 0, 255, 127} // BGRA, straight alpha
	if string(got) != string(want) {
		t.Fatalf("iconPixels = %v, want %v", got, want)
	}

	same := iconPixels(img, 2)
	if len(same) != 16 || same[0] != 0 || same[2] != 255 || same[3] != 255 || same[15] != 0 {
		t.Fatalf("iconPixels at full size = %v", same)
	}

	up := iconPixels(img, 4)
	if len(up) != 64 || up[3] != 255 || up[63] != 0 {
		t.Fatalf("iconPixels scaled up = %v", up)
	}
}
