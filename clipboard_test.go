package shell

import (
	"encoding/base64"
	"reflect"
	"testing"
)

func clipboardExample() ClipboardItem {
	png, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/d4sAAAAASUVORK5CYII=")
	return ClipboardItem{
		"text/plain":            []byte("Zürich\n🍎"),
		"text/html":             []byte("<b>Zürich</b><br>🍎"),
		"image/png":             png,
		"text/rtf":              []byte("{\\rtf1 Hello}"),
		"application/x-example": {0, 1, 255, 0},
		"application/json":      []byte(`{"x":1}`),
	}
}

func TestClipboardItem(t *testing.T) {
	for _, item := range []ClipboardItem{clipboardExample(), {"text/plain": {}}} {
		data, err := encodeClipboard(item)
		if err != nil {
			t.Fatal(err)
		}
		got, err := decodeClipboard(data)
		if err != nil || !reflect.DeepEqual(got, item) {
			t.Fatalf("clipboard round trip = %q, %v, want %q", got, err, item)
		}
	}
	for _, item := range []ClipboardItem{nil, {"PNG": {1}}, {"text/html; charset=UTF-8": {}}, {"text/plain": {0}}, {"text/plain": {0xff}}} {
		if _, err := encodeClipboard(item); err == nil {
			t.Errorf("invalid clipboard item %q accepted", item)
		}
	}
	if err := WriteClipboard(clipboardExample()); err != errWindowNotRunning {
		t.Errorf("write outside Run: %v", err)
	}
	if _, err := ReadClipboard(); err != errWindowNotRunning {
		t.Errorf("read outside Run: %v", err)
	}
}

func TestClipboardCustomCannotOverrideNative(t *testing.T) {
	data := clipboardData{clipCustom: []byte(`{"text/plain":"ZXZpbA==","PNG":"Cg=="}`)}
	got, err := decodeClipboard(data)
	if err != nil || len(got) != 0 {
		t.Fatalf("unexpected custom formats %q, %v", got, err)
	}
}

func TestWindowsClipboardFormats(t *testing.T) {
	data, err := encodeClipboard(clipboardExample())
	if err != nil {
		t.Fatal(err)
	}
	for i, b := range data {
		wire := windowsClipboardBytes(i, b)
		got, err := fromWindowsClipboard(i, append(wire, 0, 0, 0))
		if err != nil || !reflect.DeepEqual(got, b) {
			t.Fatalf("windows format %d = %q, %v, want %q", i, got, err, b)
		}
	}
	for _, bad := range []string{"", "StartFragment:4\nEndFragment:3\n", "StartFragment:-1\nEndFragment:10\n", "StartFragment:1\nEndFragment:999\n"} {
		if _, err := htmlFragment([]byte(bad)); err == nil {
			t.Errorf("accepted invalid HTML offsets in %q", bad)
		}
	}
}
