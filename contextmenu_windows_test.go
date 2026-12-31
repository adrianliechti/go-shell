//go:build windows

package shell

import (
	"slices"
	"testing"
	"unsafe"
)

func TestMenuLabelKeepsAmpersandsAndTabs(t *testing.T) {
	if got := menuLabel("Search for \u201cR&D\tlab\u201d"); got != "Search for \u201cR&&D lab\u201d" {
		t.Fatalf("menuLabel = %q", got)
	}
}

func TestMenuIconDrawsTheGlyphInTheColorOfTheMenu(t *testing.T) {
	const size = 32

	strongest := func(dark, disabled bool) byte {
		t.Helper()

		bitmap, pixels := menuIcon("\uE8C8", size, dark, disabled) // Copy
		if bitmap == 0 {
			t.Fatal("no bitmap")
		}
		defer procDeleteObject.Call(bitmap)

		if len(pixels) != size*size*4 {
			t.Fatalf("%d bytes of pixels", len(pixels))
		}

		var alphas []byte
		for p := range slices.Chunk(pixels, 4) {
			want := byte(0)
			if dark {
				want = p[3]
			}
			if p[0] != want || p[1] != want || p[2] != want {
				t.Fatalf("dark %v: pixel %v is not premultiplied", dark, p)
			}
			alphas = append(alphas, p[3])
		}

		if slices.Min(alphas) != 0 {
			t.Error("the glyph has no transparent background")
		}
		return slices.Max(alphas)
	}

	for _, dark := range []bool{false, true} {
		on, off := strongest(dark, false), strongest(dark, true)
		if on < 128 || off == 0 || off >= on {
			t.Errorf("dark %v: alpha %d enabled, %d disabled", dark, on, off)
		}
	}
}

func TestMenuIconsAreSetOnTheItemsWithAGlyph(t *testing.T) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		t.Fatal("no menu")
	}
	defer procDestroyMenu.Call(menu)

	items := []MenuItem{{Title: "Copy", Command: "copy", Glyph: "\uE8C8"}, {Separator: true}, {Title: "Other", Command: "other"}}
	for i, item := range items {
		procAppendMenu.Call(menu, mfString, uintptr(i+1), uintptr(unsafe.Pointer(utf16(item.Title))))
	}

	icons := setMenuIcons(menu, items, point{})
	for _, icon := range icons {
		defer procDeleteObject.Call(icon)
	}
	if len(icons) != 1 {
		t.Fatalf("%d icons, want 1", len(icons))
	}

	getMenuItemInfo := user32.NewProc("GetMenuItemInfoW")
	for i, want := range []uintptr{icons[0], 0, 0} {
		info := menuItemInfo{Mask: miimBitmap}
		info.CbSize = uint32(unsafe.Sizeof(info))
		if ok, _, err := getMenuItemInfo.Call(menu, uintptr(i+1), 0, uintptr(unsafe.Pointer(&info))); ok == 0 {
			t.Fatal(err)
		}
		if info.BmpItem != want {
			t.Errorf("item %d has bitmap %x, want %x", i, info.BmpItem, want)
		}
	}
}
