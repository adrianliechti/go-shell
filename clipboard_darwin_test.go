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
