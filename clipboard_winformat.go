package shell

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
	utf16codec "unicode/utf16"
)

// Windows' HTML Format uses byte offsets into a UTF-8 document, including
// the fixed-width header. The application supplies just the fragment.
func windowsHTML(fragment []byte) []byte {
	const header = "Version:1.0\r\nStartHTML:%010d\r\nEndHTML:%010d\r\nStartFragment:%010d\r\nEndFragment:%010d\r\n"
	const prefix = "<html><body><!--StartFragment-->"
	const suffix = "<!--EndFragment--></body></html>"
	h := len(fmt.Sprintf(header, 0, 0, 0, 0))
	start := h + len(prefix)
	end := start + len(fragment)
	b := fmt.Appendf(nil, header, h, end+len(suffix), start, end)
	b = append(b, prefix...)
	b = append(b, fragment...)
	b = append(b, suffix...)
	return append(b, 0)
}

func htmlFragment(b []byte) ([]byte, error) {
	offset := func(key string) int {
		_, value, ok := bytes.Cut(b, []byte(key))
		if ok {
			line, _, _ := bytes.Cut(value, []byte("\n"))
			if n, err := strconv.Atoi(string(bytes.TrimSpace(line))); err == nil {
				return n
			}
		}
		return -1
	}
	start, end := offset("StartFragment:"), offset("EndFragment:")
	if start < 0 || end < start || end > len(b) {
		return nil, errors.New("shell: invalid clipboard HTML fragment")
	}
	return b[start:end], nil
}

func windowsClipboardBytes(i int, b []byte) []byte {
	switch i {
	case clipText:
		text := strings.ReplaceAll(string(b), "\r\n", "\n")
		units := utf16codec.Encode([]rune(strings.ReplaceAll(text, "\n", "\r\n")))
		out := make([]byte, 2*(len(units)+1))
		for j, u := range units {
			binary.LittleEndian.PutUint16(out[2*j:], u)
		}
		return out
	case clipHTML:
		return windowsHTML(b)
	case clipRTF, clipCustom:
		return append(bytes.Clone(b), 0)
	}
	return b
}

func fromWindowsClipboard(i int, b []byte) ([]byte, error) {
	switch i {
	case clipText:
		var units []uint16
		for len(b) >= 2 {
			u := binary.LittleEndian.Uint16(b)
			if u == 0 {
				break
			}
			units = append(units, u)
			b = b[2:]
		}
		return []byte(strings.ReplaceAll(string(utf16codec.Decode(units)), "\r\n", "\n")), nil
	case clipHTML:
		return htmlFragment(b)
	case clipRTF, clipCustom:
		return bytes.TrimRight(b, "\x00"), nil
	case clipPNG:
		// GlobalSize may include allocation padding after the IEND chunk.
		return bytes.TrimRight(b, "\x00"), nil
	}
	return b, nil
}
