package shell

import (
	"errors"
	"strings"
	"sync"
)

// FilePickerOptions configures the native open panel. Extensions are file
// name suffixes such as "png" or ".jpg". An empty list shows all files.
type FilePickerOptions struct {
	Title      string
	Multiple   bool
	Extensions []string
}

// SaveFileOptions configures the native save panel. Name is a suggested
// file name. Extensions have the same meaning as in FilePickerOptions.
type SaveFileOptions struct {
	Title      string
	Name       string
	Extensions []string
}

// PickFiles returns the selected paths, or nil on cancellation. Like all
// dialogs it must be called while Run is active, off the main goroutine.
func PickFiles(opts FilePickerOptions) ([]string, error) {
	return pickPaths(fileDialog{title: opts.Title, multiple: opts.Multiple, extensions: opts.Extensions})
}

// PickFolder returns the selected directory, or "" on cancellation.
// Like PickFiles, call it off the main goroutine while Run is active.
func PickFolder(title string) (string, error) {
	return pickPath(fileDialog{title: title, folder: true})
}

// SaveFile asks for a destination and returns its path, or "" on
// cancellation. It does not create or write the file. Call it off the
// main goroutine while Run is active.
func SaveFile(opts SaveFileOptions) (string, error) {
	return pickPath(fileDialog{title: opts.Title, save: true, name: opts.Name, extensions: opts.Extensions})
}

// ShowMessage waits for the user to dismiss an informational message.
// Call it off the main goroutine while Run is active.
func ShowMessage(title, message string) error {
	_, err := showMessage(title, message, false)
	return err
}

// Confirm returns true only when the user chooses OK. Call it off the
// main goroutine while Run is active.
func Confirm(title, message string) (bool, error) {
	return showMessage(title, message, true)
}

// Avoid nested modal loops or attaching several sheets to the same window.
var dialogMu sync.Mutex

func beginDialog() error {
	if !running.Load() {
		return errWindowNotRunning
	}
	if !dialogMu.TryLock() {
		return errors.New("shell: a dialog or menu is already open")
	}
	return nil
}

func showMessage(title, message string, confirm bool) (bool, error) {
	if err := beginDialog(); err != nil {
		return false, err
	}
	defer dialogMu.Unlock()
	return messageDialog(title, message, confirm)
}

type fileDialog struct {
	title, name            string
	extensions             []string
	folder, multiple, save bool
}

func pickPath(d fileDialog) (string, error) {
	paths, err := pickPaths(d)
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

func pickPaths(d fileDialog) ([]string, error) {
	if err := beginDialog(); err != nil {
		return nil, err
	}
	defer dialogMu.Unlock()
	d.extensions = fileExtensions(d.extensions)
	return openDialog(d)
}

// Only pass literal suffixes to the native filter, never glob patterns.
func fileExtensions(in []string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, ext := range in {
		ext = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
		if ext == "" || seen[ext] || strings.ContainsAny(ext, "\x00\r\n/\\*?:;,\"<>|") || strings.HasPrefix(ext, ".") {
			continue
		}
		out = append(out, ext)
		seen[ext] = true
	}
	return out
}
