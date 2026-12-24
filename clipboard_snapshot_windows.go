package shell

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"syscall"
	"unsafe"
)

var (
	procEnumClipboardFormats       = user32.NewProc("EnumClipboardFormats")
	procGetClipboardFormatName     = user32.NewProc("GetClipboardFormatNameW")
	procGetClipboardSequenceNumber = user32.NewProc("GetClipboardSequenceNumber")
)

// maxSnapshotBytes bounds what a snapshot keeps: a clipboard holding a huge
// image or table is better left alone than copied into memory.
const maxSnapshotBytes = 256 << 20

var standardFormatNames = map[uint32]string{
	1: "CF_TEXT", 2: "CF_BITMAP", 3: "CF_METAFILEPICT", 4: "CF_SYLK", 5: "CF_DIF", 6: "CF_TIFF",
	7: "CF_OEMTEXT", 8: "CF_DIB", 9: "CF_PALETTE", 10: "CF_PENDATA", 11: "CF_RIFF", 12: "CF_WAVE",
	13: "CF_UNICODETEXT", 14: "CF_ENHMETAFILE", 15: "CF_HDROP", 16: "CF_LOCALE", 17: "CF_DIBV5",
}

const (
	cfBitmap       = 2
	cfMetafilePict = 3
	cfDIB          = 8
	cfPalette      = 9
	cfEnhMetafile  = 14
	cfDIBV5        = 17
)

func clipboardFormatName(format uint32) string {
	if name, ok := standardFormatNames[format]; ok {
		return name
	}

	if format >= 0xC000 {
		var buf [256]uint16

		if n, _, _ := procGetClipboardFormatName.Call(uintptr(format), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); n > 0 {
			return syscall.UTF16ToString(buf[:n])
		}
	}

	return fmt.Sprintf("format %#x", format)
}

// handleFormat reports whether the data of a format is a GDI handle rather than
// global memory, so a snapshot cannot copy it, and whether that is worth
// reporting. The owner-display formats, 0x80 to 0x8E, only exist while their
// owner paints them.
func handleFormat(format uint32) (handle, report bool) {
	switch {
	case format == cfBitmap, format == cfPalette, format == cfMetafilePict, format == cfEnhMetafile:
		return true, true
	case format >= 0x80 && format <= 0x8E:
		return true, false
	case format >= 0x300 && format <= 0x3FF: // CF_GDIOBJFIRST..LAST
		return true, true
	}

	return false, false
}

func clipboardSequence() uint32 {
	n, _, _ := procGetClipboardSequenceNumber.Call()
	return uint32(n)
}

func snapshotClipboard() (*ClipboardSnapshot, error) {
	snap := &ClipboardSnapshot{}

	err := withClipboard(func() error {
		snap.sequence = clipboardSequence()

		var (
			format uintptr
			total  int
			held   = map[uint32]bool{}
		)

		for {
			next, _, err := procEnumClipboardFormats.Call(format)
			if next == 0 {
				if errno, ok := err.(syscall.Errno); ok && errno != 0 {
					return err
				}

				break
			}

			format = next
			id, name := uint32(format), clipboardFormatName(uint32(format))

			if handle, report := handleFormat(id); handle {
				if report {
					snap.skipped = append(snap.skipped, name)
				}

				continue
			}

			h, _, _ := procGetClipboardData.Call(format)
			if h == 0 {
				snap.skipped = append(snap.skipped, name)
				continue
			}

			size, _, _ := procGlobalSize.Call(h)
			if total+int(size) > maxSnapshotBytes {
				snap.skipped = append(snap.skipped, name)
				continue
			}

			entry := snapshotEntry{format: id, name: name, data: []byte{}}

			if size > 0 {
				p, _, _ := procGlobalLock.Call(h)
				if p == 0 {
					snap.skipped = append(snap.skipped, name)
					continue
				}

				entry.data = bytes.Clone(unsafe.Slice((*byte)(unsafe.Pointer(p)), size))
				procGlobalUnlock.Call(h)
			}

			total += len(entry.data)
			held[id] = true
			snap.entries = append(snap.entries, entry)
		}

		// A bitmap and its palette are views of the DIB, which is copied; not
		// having copied them loses nothing.
		if held[cfDIB] || held[cfDIBV5] {
			snap.skipped = withoutNames(snap.skipped, "CF_BITMAP", "CF_PALETTE")
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return snap, nil
}

func withoutNames(names []string, drop ...string) []string {
	var kept []string

	for _, n := range names {
		if !slices.Contains(drop, n) {
			kept = append(kept, n)
		}
	}

	return kept
}

func allocGlobal(b []byte) (uintptr, error) {
	h, _, err := procGlobalAlloc.Call(0x42, uintptr(max(1, len(b)))) // GMEM_MOVEABLE | GMEM_ZEROINIT
	if h == 0 {
		return 0, err
	}

	p, _, err := procGlobalLock.Call(h)
	if p == 0 {
		procGlobalFree.Call(h)
		return 0, err
	}

	copy(unsafe.Slice((*byte)(unsafe.Pointer(p)), len(b)), b)
	procGlobalUnlock.Call(h)

	return h, nil
}

func restoreClipboard(s *ClipboardSnapshot) error {
	// Allocate everything before clearing the clipboard: running out of memory
	// then leaves the clipboard as it is. SetClipboardData takes ownership of
	// each handle it accepts.
	handles := make([]uintptr, len(s.entries))

	defer func() {
		for _, h := range handles {
			if h != 0 {
				procGlobalFree.Call(h)
			}
		}
	}()

	for i, e := range s.entries {
		h, err := allocGlobal(e.data)
		if err != nil {
			return fmt.Errorf("shell: restore clipboard: %w", err)
		}

		handles[i] = h
	}

	return withClipboard(func() error {
		if r, _, err := procEmptyClipboard.Call(); r == 0 {
			return err
		}

		var failed []string

		for i, h := range handles {
			if r, _, _ := procSetClipboardData.Call(uintptr(s.entries[i].format), h); r == 0 {
				failed = append(failed, s.entries[i].name)
				continue
			}

			handles[i] = 0
		}

		if len(failed) != 0 {
			return fmt.Errorf("shell: restore clipboard: %d of %d formats could not be put back: %s", len(failed), len(handles), strings.Join(failed, ", "))
		}

		return nil
	})
}
