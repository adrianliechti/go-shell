//go:build windows

package shell

import "unsafe"

var (
	procSetMenuInfo        = user32.NewProc("SetMenuInfo")
	procSetMenuItemInfo    = user32.NewProc("SetMenuItemInfoW")
	procCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC           = gdi32.NewProc("DeleteDC")
	procGdiFlush           = gdi32.NewProc("GdiFlush")
)

const (
	mimStyle      = 0x00000010
	mnsCheckOrBmp = 0x04000000

	miimBitmap = 0x00000080
)

type menuInfo struct {
	CbSize        uint32
	Mask          uint32
	Style         uint32
	MaxHeight     uint32
	Back          uintptr
	ContextHelpID uint32
	MenuData      uintptr
}

type menuItemInfo struct {
	CbSize       uint32
	Mask         uint32
	Type         uint32
	State        uint32
	ID           uint32
	SubMenu      uintptr
	BmpChecked   uintptr
	BmpUnchecked uintptr
	ItemData     uintptr
	TypeData     *uint16
	Cch          uint32
	BmpItem      uintptr
}

// setMenuIcons draws the glyphs of a popup menu's items, which have the IDs of
// trackMenu, for a menu that opens at pt. The caller deletes the bitmaps that
// it returns once the menu is gone: a menu does not own them.
func setMenuIcons(menu uintptr, items []MenuItem, pt point) []uintptr {
	size := 16 * monitorDPI(rect{Left: pt.X, Top: pt.Y, Right: pt.X + 1, Bottom: pt.Y + 1}) / 96
	dark := darkMode()

	var bitmaps []uintptr

	for i, item := range items {
		if item.Separator || item.Glyph == "" {
			continue
		}

		bitmap, _ := menuIcon(item.Glyph, size, dark, item.Disabled)
		if bitmap == 0 {
			continue
		}

		bitmaps = append(bitmaps, bitmap)

		info := menuItemInfo{Mask: miimBitmap, BmpItem: bitmap}
		info.CbSize = uint32(unsafe.Sizeof(info))
		procSetMenuItemInfo.Call(menu, uintptr(i+1), 0, uintptr(unsafe.Pointer(&info)))
	}

	if len(bitmaps) > 0 {
		// Icons take the column of the check marks, instead of one after it.
		info := menuInfo{Mask: mimStyle, Style: mnsCheckOrBmp}
		info.CbSize = uint32(unsafe.Sizeof(info))
		procSetMenuInfo.Call(menu, uintptr(unsafe.Pointer(&info)))
	}

	return bitmaps
}

// menuIcon draws a glyph of the icon font in the color of a menu's text. It
// returns a 32-bit bitmap with premultiplied alpha, as menus take them, and
// its pixels, which are valid until the bitmap is deleted.
func menuIcon(glyph string, size int, dark, disabled bool) (uintptr, []byte) {
	hdc, _, _ := procCreateCompatibleDC.Call(0)
	if hdc == 0 {
		return 0, nil
	}
	defer procDeleteDC.Call(hdc)

	font := createGlyphFont(-int32(size)) // of the character, not its cell
	if font == 0 {
		return 0, nil
	}
	defer procDeleteObject.Call(font)

	header := bitmapInfoHeader{
		Width:    int32(size),
		Height:   -int32(size), // top-down rows
		Planes:   1,
		BitCount: 32,
	}
	header.Size = uint32(unsafe.Sizeof(header))

	var bits unsafe.Pointer
	bitmap, _, _ := procCreateDIBSection.Call(0, uintptr(unsafe.Pointer(&header)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bitmap == 0 || bits == nil {
		return 0, nil
	}

	oldBitmap, _, _ := procSelectObject.Call(hdc, bitmap)
	oldFont, _, _ := procSelectObject.Call(hdc, font)

	procSetBkMode.Call(hdc, transparentBkMode)
	procSetTextColor.Call(hdc, 0x00FFFFFF)
	drawGlyph(hdc, rect{Right: int32(size), Bottom: int32(size)}, glyph)
	procGdiFlush.Call()

	procSelectObject.Call(hdc, oldFont)
	procSelectObject.Call(hdc, oldBitmap)

	pixels := unsafe.Slice((*byte)(bits), size*size*4)
	tintCoverage(pixels, dark, disabled)

	return bitmap, pixels
}

// tintCoverage turns white text on black, for which GDI leaves alpha at 0,
// into black or white text with premultiplied alpha. ClearType covers the
// channels of a pixel differently: their average is the pixel's coverage.
func tintCoverage(pixels []byte, dark, disabled bool) {
	for i := 0; i+3 < len(pixels); i += 4 {
		alpha := (int(pixels[i]) + int(pixels[i+1]) + int(pixels[i+2])) / 3
		if disabled {
			alpha = alpha * 2 / 5
		}

		var c byte
		if dark {
			c = byte(alpha)
		}

		pixels[i], pixels[i+1], pixels[i+2], pixels[i+3] = c, c, c, byte(alpha)
	}
}
