package shell

import (
	"slices"
	"testing"
)

func TestFileExtensions(t *testing.T) {
	in := []string{" .PNG", "jpg", "png", "tar.gz", "", ".", "../bad", "a;*.exe", "*.js", "tab,txt", "a\x00b"}
	if got := fileExtensions(in); !slices.Equal(got, []string{"png", "jpg", "tar.gz"}) {
		t.Fatalf("file extensions = %q", got)
	}
}

func TestDialogsOutsideRun(t *testing.T) {
	if paths, err := PickFiles(FilePickerOptions{Multiple: true}); err != errWindowNotRunning || paths != nil {
		t.Errorf("PickFiles = %q, %v", paths, err)
	}
	if path, err := PickFolder(""); err != errWindowNotRunning || path != "" {
		t.Errorf("PickFolder = %q, %v", path, err)
	}
	if path, err := SaveFile(SaveFileOptions{}); err != errWindowNotRunning || path != "" {
		t.Errorf("SaveFile = %q, %v", path, err)
	}
	if ok, err := Confirm("", ""); err != errWindowNotRunning || ok {
		t.Errorf("Confirm = %v, %v", ok, err)
	}
	if err := ShowMessage("", ""); err != errWindowNotRunning {
		t.Errorf("ShowMessage = %v", err)
	}
}
