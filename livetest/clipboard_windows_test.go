//go:build windows

package livetest

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"
	"time"
	"unsafe"

	shell "github.com/adrianliechti/go-shell"
	"golang.org/x/sys/windows"
)

var (
	kernel32                     = windows.NewLazySystemDLL("kernel32.dll")
	procOpenClipboard            = user32.NewProc("OpenClipboard")
	procCloseClipboard           = user32.NewProc("CloseClipboard")
	procEmptyClipboard           = user32.NewProc("EmptyClipboard")
	procSetClipboardData         = user32.NewProc("SetClipboardData")
	procGetClipboardData         = user32.NewProc("GetClipboardData")
	procEnumClipboardFormats     = user32.NewProc("EnumClipboardFormats")
	procRegisterClipboardFormatW = user32.NewProc("RegisterClipboardFormatW")
	procGlobalAlloc              = kernel32.NewProc("GlobalAlloc")
	procGlobalLock               = kernel32.NewProc("GlobalLock")
	procGlobalUnlock             = kernel32.NewProc("GlobalUnlock")
	procGlobalSize               = kernel32.NewProc("GlobalSize")
	procCreateBitmap             = gdi32.NewProc("CreateBitmap")
)

const (
	cfUnicodeText = 13
	cfDIB         = 8
	cfHDrop       = 15
	cfPrivate     = 0x2F0
)

type rawFormat struct {
	id   uint32
	data []byte
}

func registerFormat(t *testing.T, name string) uint32 {
	t.Helper()

	p, _ := windows.UTF16PtrFromString(name)

	id, _, err := procRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(p)))
	if id == 0 {
		t.Fatalf("RegisterClipboardFormat(%q): %v", name, err)
	}

	return uint32(id)
}

// openRaw opens the clipboard the way an unrelated app would, with no owner.
func openRaw(t *testing.T) {
	t.Helper()

	for range 100 {
		if r, _, _ := procOpenClipboard.Call(0); r != 0 {
			return
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Skip("the clipboard is held by another process")
}

func setRaw(t *testing.T, formats ...rawFormat) {
	t.Helper()

	openRaw(t)
	defer procCloseClipboard.Call()

	procEmptyClipboard.Call()

	for _, f := range formats {
		h, _, err := procGlobalAlloc.Call(0x2, uintptr(max(1, len(f.data)))) // GMEM_MOVEABLE
		if h == 0 {
			t.Fatalf("GlobalAlloc: %v", err)
		}

		p, _, _ := procGlobalLock.Call(h)
		copy(unsafe.Slice((*byte)(unsafe.Pointer(p)), len(f.data)), f.data)
		procGlobalUnlock.Call(h)

		if r, _, err := procSetClipboardData.Call(uintptr(f.id), h); r == 0 {
			t.Fatalf("SetClipboardData(%#x): %v", f.id, err)
		}
	}
}

// readRaw returns every format held in plain memory.
func readRaw(t *testing.T) map[uint32][]byte {
	t.Helper()

	openRaw(t)
	defer procCloseClipboard.Call()

	got := map[uint32][]byte{}

	var id uintptr

	for {
		id, _, _ = procEnumClipboardFormats.Call(id)
		if id == 0 {
			return got
		}

		if id == 2 || id == 3 || id == 9 || id == 14 || id >= 0x80 && id <= 0x8E || id >= 0x300 && id <= 0x3FF {
			continue
		}

		h, _, _ := procGetClipboardData.Call(id)
		if h == 0 {
			continue
		}

		size, _, _ := procGlobalSize.Call(h)
		p, _, _ := procGlobalLock.Call(h)
		got[uint32(id)] = bytes.Clone(unsafe.Slice((*byte)(unsafe.Pointer(p)), size))
		procGlobalUnlock.Call(h)
	}
}

func utf16Bytes(s string) []byte {
	u, _ := windows.UTF16FromString(s)
	b := make([]byte, len(u)*2)

	for i, c := range u {
		binary.LittleEndian.PutUint16(b[i*2:], c)
	}

	return b
}

// dib is a 1x1, 32-bit device independent bitmap.
func dib() []byte {
	b := make([]byte, 44)
	binary.LittleEndian.PutUint32(b[0:], 40) // header size
	binary.LittleEndian.PutUint32(b[4:], 1)  // width
	binary.LittleEndian.PutUint32(b[8:], 1)  // height
	binary.LittleEndian.PutUint16(b[12:], 1) // planes
	binary.LittleEndian.PutUint16(b[14:], 32)
	binary.LittleEndian.PutUint32(b[20:], 4) // image size
	copy(b[40:], []byte{0x10, 0x80, 0xF0, 0xFF})

	return b
}

// guardClipboard gives the user's clipboard back when the test is done.
func guardClipboard(t *testing.T) {
	t.Helper()

	keep, err := shell.SnapshotClipboard()
	if err != nil {
		t.Fatalf("SnapshotClipboard: %v", err)
	}

	t.Cleanup(func() {
		if err := keep.Restore(); err != nil {
			t.Errorf("giving the clipboard back: %v", err)
		}
	})
}

func TestSnapshotRestoresEveryFormat(t *testing.T) {
	guardClipboard(t)

	html := registerFormat(t, "HTML Format")
	custom := registerFormat(t, "GoShell.LiveTest.Custom")

	want := []rawFormat{
		{cfUnicodeText, utf16Bytes("dictated text")},
		{html, []byte("Version:1.0\r\n<b>bold</b>\x00")},
		{cfHDrop, append([]byte{20, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0}, utf16Bytes("C:\\a.txt\x00")...)},
		{custom, []byte{0, 1, 2, 255}},
		{cfDIB, dib()},
		{cfPrivate, []byte("private")},
	}

	setRaw(t, want...)

	snap, err := shell.SnapshotClipboard()
	if err != nil {
		t.Fatalf("SnapshotClipboard: %v", err)
	}

	for _, name := range []string{"CF_UNICODETEXT", "HTML Format", "CF_HDROP", "GoShell.LiveTest.Custom", "CF_DIB", "format 0x2f0"} {
		if !slices.Contains(snap.Formats(), name) {
			t.Errorf("snapshot lacks %s; has %v", name, snap.Formats())
		}
	}

	if len(snap.Skipped()) != 0 {
		t.Errorf("Skipped = %v, want none", snap.Skipped())
	}

	if snap.Sequence() == 0 || snap.Sequence() != shell.ClipboardSequence() {
		t.Errorf("snapshot sequence %d, clipboard sequence %d", snap.Sequence(), shell.ClipboardSequence())
	}

	// Somebody else takes the clipboard.
	if err := shell.WriteClipboard(shell.ClipboardItem{"text/plain": []byte("other")}); err != nil {
		t.Fatalf("WriteClipboard: %v", err)
	}

	if shell.ClipboardSequence() == snap.Sequence() {
		t.Fatal("the clipboard sequence did not change when the clipboard did")
	}

	if _, ok := readRaw(t)[custom]; ok {
		t.Fatal("the custom format survived another write; the test proves nothing")
	}

	if err := snap.Restore(); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	got := readRaw(t)

	for _, f := range want {
		if !bytes.Equal(got[f.id], f.data) {
			t.Errorf("format %#x after restore = %q, want %q", f.id, got[f.id], f.data)
		}
	}

	again, err := shell.SnapshotClipboard()
	if err != nil {
		t.Fatal(err)
	}

	order := func(names []string) []string {
		var kept []string

		for _, n := range names {
			if slices.Contains([]string{"CF_UNICODETEXT", "HTML Format", "CF_HDROP", "GoShell.LiveTest.Custom", "CF_DIB", "format 0x2f0"}, n) {
				kept = append(kept, n)
			}
		}

		return kept
	}

	if !slices.Equal(order(again.Formats()), order(snap.Formats())) {
		t.Errorf("format order after restore = %v, before %v", order(again.Formats()), order(snap.Formats()))
	}
}

func TestSnapshotOfAnEmptyClipboardRestoresToEmpty(t *testing.T) {
	guardClipboard(t)

	setRaw(t) // empties it

	snap, err := shell.SnapshotClipboard()
	if err != nil {
		t.Fatal(err)
	}

	if len(snap.Formats()) != 0 {
		t.Fatalf("snapshot of an empty clipboard has %v", snap.Formats())
	}

	if err := shell.WriteClipboard(shell.ClipboardItem{"text/plain": []byte("something")}); err != nil {
		t.Fatal(err)
	}

	if err := snap.Restore(); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	if got := readRaw(t); len(got) != 0 {
		t.Fatalf("clipboard after restoring an empty snapshot holds %d formats", len(got))
	}
}

func TestSnapshotDoesNotReportTheBitmapOfACopiedDIB(t *testing.T) {
	guardClipboard(t)

	// An app that puts a GDI bitmap on the clipboard gets a DIB made for it.
	pixel := []byte{0x10, 0x80, 0xF0, 0xFF}

	bmp, _, err := procCreateBitmap.Call(1, 1, 1, 32, uintptr(unsafe.Pointer(&pixel[0])))
	if bmp == 0 {
		t.Fatalf("CreateBitmap: %v", err)
	}

	openRaw(t)
	procEmptyClipboard.Call()

	if r, _, err := procSetClipboardData.Call(2, bmp); r == 0 {
		procCloseClipboard.Call()
		t.Fatalf("SetClipboardData(CF_BITMAP): %v", err)
	}

	procCloseClipboard.Call()

	snap, err := shell.SnapshotClipboard()
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Contains(snap.Formats(), "CF_DIB") {
		t.Fatalf("no DIB in %v", snap.Formats())
	}

	if len(snap.Skipped()) != 0 {
		t.Fatalf("Skipped = %v; the bitmap is covered by the DIB", snap.Skipped())
	}

	shell.WriteClipboard(shell.ClipboardItem{"text/plain": []byte("other")})

	if err := snap.Restore(); err != nil {
		t.Fatal(err)
	}

	if len(readRaw(t)[cfDIB]) < 44 {
		t.Fatal("the DIB did not come back")
	}
}
