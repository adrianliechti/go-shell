package shell

import "errors"

// maxSnapshotBytes bounds what a snapshot keeps: a clipboard holding a huge
// image or table is better left alone than copied into memory.
const maxSnapshotBytes = 256 << 20

// ClipboardSnapshot is a copy of everything on the system clipboard: every
// format an application put there, not only the types ClipboardItem knows. An
// app that borrows the clipboard, to paste text for example, takes a snapshot
// first and restores it afterwards, so the user finds nothing changed.
//
// Formats that do not live in plain memory cannot be copied, such as bitmaps
// owned by a handle that has no memory form and virtual files an app offers
// through a stream. Skipped names them, so the caller can decide whether the
// restore is good enough.
type ClipboardSnapshot struct {
	entries  []snapshotEntry
	skipped  []string
	sequence uint32
}

type snapshotEntry struct {
	format uint32 // Windows format ID or macOS pasteboard item index
	name   string
	data   []byte
}

// SnapshotClipboard copies everything on the clipboard. An empty clipboard
// gives an empty snapshot, which restores to an empty clipboard. Call it from a
// worker goroutine while Run is active.
func SnapshotClipboard() (*ClipboardSnapshot, error) {
	clipboardMu.Lock()
	defer clipboardMu.Unlock()

	if !running.Load() {
		return nil, errWindowNotRunning
	}

	return snapshotClipboard()
}

// Restore replaces the clipboard with the snapshot, formats in their original
// order. It does not look at what is on the clipboard now: check
// ClipboardSequence first to leave alone what the user copied in the meantime.
// A format that cannot be put back does not stop the others; the error says how
// many failed.
func (s *ClipboardSnapshot) Restore() error {
	if s == nil {
		return errors.New("shell: nil clipboard snapshot")
	}

	clipboardMu.Lock()
	defer clipboardMu.Unlock()

	if !running.Load() {
		return errWindowNotRunning
	}

	return restoreClipboard(s)
}

// Sequence is the clipboard sequence number when the snapshot was taken.
func (s *ClipboardSnapshot) Sequence() uint32 { return s.sequence }

// Formats names the formats the snapshot holds, in clipboard order.
func (s *ClipboardSnapshot) Formats() []string {
	names := make([]string, len(s.entries))
	for i, e := range s.entries {
		names[i] = e.name
	}

	return names
}

// Skipped names the formats on the clipboard that the snapshot could not copy.
func (s *ClipboardSnapshot) Skipped() []string { return append([]string(nil), s.skipped...) }

// ClipboardSequence is a number the system raises each time the clipboard
// changes, whoever changes it. Compare it to tell whether the clipboard still
// holds what was put there: read it right after a write, and again before
// restoring a snapshot. It is 0 when the system cannot say. It needs no running
// app.
func ClipboardSequence() uint32 { return clipboardSequence() }
