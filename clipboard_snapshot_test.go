package shell

import (
	"errors"
	"testing"
)

func TestSnapshotNeedsARunningApp(t *testing.T) {
	if _, err := SnapshotClipboard(); !errors.Is(err, errWindowNotRunning) && !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("SnapshotClipboard without Run = %v, want errWindowNotRunning", err)
	}

	snap := &ClipboardSnapshot{}
	if err := snap.Restore(); !errors.Is(err, errWindowNotRunning) {
		t.Fatalf("Restore without Run = %v, want errWindowNotRunning", err)
	}
}

func TestRestoreOfANilSnapshot(t *testing.T) {
	var snap *ClipboardSnapshot
	if err := snap.Restore(); err == nil {
		t.Fatal("restoring a nil snapshot succeeded")
	}
}

func TestSnapshotDescribesItself(t *testing.T) {
	snap := &ClipboardSnapshot{
		entries:  []snapshotEntry{{format: 13, name: "CF_UNICODETEXT"}, {format: 0xC001, name: "Custom"}},
		skipped:  []string{"Virtual"},
		sequence: 42,
	}

	if got := snap.Formats(); len(got) != 2 || got[0] != "CF_UNICODETEXT" || got[1] != "Custom" {
		t.Fatalf("Formats = %v", got)
	}

	if got := snap.Skipped(); len(got) != 1 || got[0] != "Virtual" {
		t.Fatalf("Skipped = %v", got)
	}

	if snap.Sequence() != 42 {
		t.Fatalf("Sequence = %d", snap.Sequence())
	}

	snap.Skipped()[0] = "changed"
	if snap.Skipped()[0] != "Virtual" {
		t.Fatal("Skipped exposes the snapshot's own slice")
	}
}
