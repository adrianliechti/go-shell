package shell

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"strings"
	"sync"
	"unicode/utf8"
)

// ClipboardItem holds alternate representations of one clipboard item.
// Keys are MIME types without parameters. Text is UTF-8. The native formats
// are text/plain, text/html (a fragment), text/rtf and image/png. Other
// types travel together in a private format shared by go-shell apps.
type ClipboardItem map[string][]byte

var clipboardMu sync.Mutex

// WriteClipboard replaces the system clipboard with one item. Call it from
// a worker goroutine while Run is active.
func WriteClipboard(item ClipboardItem) error {
	data, err := encodeClipboard(item)
	if err != nil {
		return err
	}
	clipboardMu.Lock()
	defer clipboardMu.Unlock()
	if !running.Load() {
		return errWindowNotRunning
	}
	return writeClipboard(data)
}

// ReadClipboard returns the supported formats of the first clipboard item.
// Call it from a worker goroutine while Run is active. The returned byte
// slices belong to the caller.
func ReadClipboard() (ClipboardItem, error) {
	clipboardMu.Lock()
	defer clipboardMu.Unlock()
	if !running.Load() {
		return nil, errWindowNotRunning
	}
	data, err := readClipboard()
	if err != nil {
		return nil, err
	}
	return decodeClipboard(data)
}

// The fixed set of native types keeps application-defined names out of
// the Windows format registry and away from privileged clipboard formats.
const (
	clipHTML = iota
	clipRTF
	clipPNG
	clipText
	clipCustom
	clipCount
)

var clipTypes = [clipCount]string{clipHTML: "text/html", clipRTF: "text/rtf", clipPNG: "image/png", clipText: "text/plain"}

type clipboardData [clipCount][]byte // nil means absent, []byte{} is present

func clipboardType(name string) (int, error) {
	typ, params, err := mime.ParseMediaType(name)
	if err != nil || len(params) != 0 || typ != name || !strings.Contains(typ, "/") || strings.Contains(typ, "*") {
		return -1, fmt.Errorf("shell: invalid clipboard MIME type %q", name)
	}
	for i, t := range clipTypes {
		if typ == t {
			return i, nil
		}
	}
	return clipCustom, nil
}

func encodeClipboard(item ClipboardItem) (clipboardData, error) {
	var data clipboardData
	if len(item) == 0 {
		return data, errors.New("shell: empty clipboard item")
	}
	custom := make(ClipboardItem)
	for name, b := range item {
		i, err := clipboardType(name)
		if err != nil {
			return data, err
		}
		if strings.HasPrefix(name, "text/") && (!utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0) {
			return data, fmt.Errorf("shell: invalid clipboard text for %q", name)
		}
		if b == nil {
			b = []byte{}
		}
		if i == clipCustom {
			custom[name] = b
		} else {
			data[i] = b
		}
	}
	if len(custom) != 0 {
		b, err := json.Marshal(custom)
		if err != nil {
			return data, err
		}
		data[clipCustom] = b
	}
	return data, nil
}

func decodeClipboard(data clipboardData) (ClipboardItem, error) {
	item := make(ClipboardItem)
	if b := data[clipCustom]; b != nil {
		var custom ClipboardItem
		if err := json.Unmarshal(b, &custom); err != nil {
			return nil, fmt.Errorf("shell: invalid custom clipboard data: %w", err)
		}
		for name, value := range custom {
			if i, err := clipboardType(name); err == nil && i == clipCustom {
				item[name] = value
			}
		}
	}
	for i, name := range clipTypes {
		if name != "" && data[i] != nil {
			item[name] = data[i]
		}
	}
	return item, nil
}
