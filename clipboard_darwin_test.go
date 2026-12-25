package shell

import (
	"crypto/rand"
	"reflect"
	"testing"
)

func TestClipboardNamedPasteboard(t *testing.T) {
	for _, item := range []ClipboardItem{clipboardExample(), {"text/plain": {}}} {
		data, err := encodeClipboard(item)
		if err != nil {
			t.Fatal(err)
		}
		got, err := roundTripPasteboard("go-shell-test-"+rand.Text(), data)
		if err != nil || !reflect.DeepEqual(got, data) {
			t.Fatalf("native clipboard = %q, %v, want %q", got, err, data)
		}
	}
}

func TestPasteboardSnapshotPreservesItemsAndPrivateTypes(t *testing.T) {
	name := "go-shell-test-" + rand.Text()
	defer releaseNamedPasteboard(name)

	want := &ClipboardSnapshot{entries: []snapshotEntry{
		{0, "public.utf8-plain-text", []byte("first")},
		{0, "com.example.private", []byte{0, 255}},
		{1, "public.utf8-plain-text", []byte("second")},
		{1, "com.example.empty", []byte{}},
	}}
	if err := restorePasteboard(name, want); err != nil {
		t.Fatal(err)
	}
	snap, err := snapshotPasteboard(name, maxSnapshotBytes)
	if err != nil || !reflect.DeepEqual(snap.entries, want.entries) || len(snap.Skipped()) != 0 {
		t.Fatalf("snapshot = %+v, %v", snap, err)
	}
	small, err := snapshotPasteboard(name, 2)
	if err != nil || len(small.Skipped()) != 2 || len(small.entries) != 2 {
		t.Fatalf("bounded snapshot = %+v, %v", small, err)
	}
	if err := restorePasteboard(name, new(ClipboardSnapshot)); err != nil {
		t.Fatal(err)
	}
	empty, err := snapshotPasteboard(name, maxSnapshotBytes)
	if err != nil || len(empty.Formats()) != 0 || empty.Sequence() == snap.Sequence() {
		t.Fatalf("empty snapshot = %+v, %v", empty, err)
	}
	if err := restorePasteboard(name, snap); err != nil {
		t.Fatal(err)
	}
	got, err := snapshotPasteboard(name, maxSnapshotBytes)
	if err != nil || !reflect.DeepEqual(got.entries, want.entries) {
		t.Fatalf("restored snapshot = %+v, %v", got, err)
	}
}
