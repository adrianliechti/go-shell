//go:build windows

package shell

import (
	"image/color"
	"testing"
	"unsafe"
)

var (
	procGetIconInfoTest = user32.NewProc("GetIconInfo")
	procGetDIBitsTest   = gdi32.NewProc("GetDIBits")
	procGetDCTest       = user32.NewProc("GetDC")
	procReleaseDCTest   = user32.NewProc("ReleaseDC")
)

// iconCenter reads the BGRA pixel at the middle of an icon's color bitmap.
func iconCenter(t *testing.T, icon uintptr, size int) [4]byte {
	t.Helper()

	var info iconInfo
	if r, _, _ := procGetIconInfoTest.Call(icon, uintptr(unsafe.Pointer(&info))); r == 0 {
		t.Fatal("GetIconInfo failed")
	}

	defer procDeleteObject.Call(info.Mask)
	defer procDeleteObject.Call(info.Color)

	header := bitmapInfoHeader{Width: int32(size), Height: -int32(size), Planes: 1, BitCount: 32}
	header.Size = uint32(unsafe.Sizeof(header))

	pixels := make([]byte, size*size*4)

	dc, _, _ := procGetDCTest.Call(0)
	defer procReleaseDCTest.Call(0, dc)

	if r, _, _ := procGetDIBitsTest.Call(dc, info.Color, 0, uintptr(size), uintptr(unsafe.Pointer(&pixels[0])), uintptr(unsafe.Pointer(&header)), 0); r == 0 {
		t.Fatal("GetDIBits failed")
	}

	at := (size/2*size + size/2) * 4

	return [4]byte(pixels[at : at+4])
}

func TestColorIconKeepsItsColors(t *testing.T) {
	const size = 16

	icon, err := colorIconFromPNG(solidPNG(t, 32, color.NRGBA{R: 255, G: 128, A: 255}), size)
	if err != nil {
		t.Fatal(err)
	}

	defer procDestroyIcon.Call(icon)

	got := iconCenter(t, icon, size) // B, G, R, A

	if got[2] != 255 || got[1] < 120 || got[1] > 136 || got[0] != 0 || got[3] != 255 {
		t.Fatalf("badge pixel BGRA = %v, want about [0 128 255 255]", got)
	}
}

func TestColorIconRejectsBadData(t *testing.T) {
	if _, err := colorIconFromPNG([]byte("nope"), 16); err == nil {
		t.Fatal("built an icon from data that is not a PNG")
	}
}
