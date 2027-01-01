package shell

import (
	"errors"
	"testing"
)

func TestDragFilesValidatesOptions(t *testing.T) {
	write := func(int, string) error { return errors.New("not called") }
	for _, opts := range []DragOptions{
		{},
		{Names: []string{"a.jpg"}},
		{Write: write},
		{Names: []string{""}, Write: write},
		{Names: []string{"a.jpg", ".."}, Write: write},
		{Names: []string{"."}, Write: write},
		{Names: []string{"a/b.jpg"}, Write: write},
		{Names: []string{"a\x00.jpg"}, Write: write},
		{Names: []string{"a\xff.jpg"}, Write: write},
	} {
		if err := opts.validate(); err == nil {
			t.Errorf("accepted %q", opts.Names)
		}
	}
	opts := DragOptions{Names: []string{"ü 1.jpg", "..hidden", "no extension"}, Write: write}
	if err := opts.validate(); err != nil {
		t.Fatal(err)
	}
	if taken, err := DragFiles(opts); err != errWindowNotRunning || taken {
		t.Fatalf("drag before Run: %v, %v", taken, err)
	}
}
