//go:build windows

package shell

import (
	"slices"
	"testing"
	"unsafe"
)

func TestHandleFormats(t *testing.T) {
	for _, tc := range []struct {
		format         uint32
		handle, report bool
	}{
		{1, false, false},       // CF_TEXT
		{13, false, false},      // CF_UNICODETEXT
		{15, false, false},      // CF_HDROP
		{cfBitmap, true, true},  // a GDI handle, reported
		{cfPalette, true, true}, // likewise
		{cfEnhMetafile, true, true},
		{0x80, true, false}, // CF_OWNERDISPLAY: only exists while its owner paints
		{0x8E, true, false},
		{0x200, false, false}, // CF_PRIVATEFIRST is plain memory
		{0x2FF, false, false},
		{0x300, true, true}, // CF_GDIOBJFIRST
		{0xC001, false, false},
	} {
		handle, report := handleFormat(tc.format)
		if handle != tc.handle || report != tc.report {
			t.Errorf("handleFormat(%#x) = %v, %v; want %v, %v", tc.format, handle, report, tc.handle, tc.report)
		}
	}
}

func TestClipboardFormatNames(t *testing.T) {
	if got := clipboardFormatName(13); got != "CF_UNICODETEXT" {
		t.Errorf("name of 13 = %q", got)
	}

	id, _, _ := procRegisterClipboardFormat.Call(uintptr(unsafe.Pointer(utf16("Companion.Test.Name"))))
	if got := clipboardFormatName(uint32(id)); got != "Companion.Test.Name" {
		t.Errorf("name of a registered format = %q", got)
	}

	if got := clipboardFormatName(0x2A5); got != "format 0x2a5" {
		t.Errorf("name of an unknown format = %q", got)
	}
}

func TestBitmapIsNotReportedWhenTheDIBIsCopied(t *testing.T) {
	got := withoutNames([]string{"CF_BITMAP", "CF_ENHMETAFILE", "CF_PALETTE"}, "CF_BITMAP", "CF_PALETTE")
	if !slices.Equal(got, []string{"CF_ENHMETAFILE"}) {
		t.Fatalf("withoutNames = %v", got)
	}
}
