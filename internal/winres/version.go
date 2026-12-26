package winres

import (
	"errors"
	"fmt"
	"math"
	"unicode/utf16"
)

// File and product versions are placeholders. The release version lives in
// the release artifacts.
func versionInfo(opts Options, lang uint16) ([]byte, error) {
	const (
		binaryValue = 0
		textValue   = 1
		unicodePage = 1200
	)
	var fields [][]byte
	for _, field := range []struct{ name, value string }{
		{"CompanyName", opts.Company},
		{"FileDescription", opts.Description},
		{"FileVersion", "0.0.0.0"},
		{"InternalName", opts.Name},
		{"OriginalFilename", opts.Name + ".exe"},
		{"ProductName", opts.Name},
		{"ProductVersion", "0.0.0.0"},
	} {
		if field.value != "" {
			fields = append(fields, versionBlock(field.name, textValue, wide(field.value)))
		}
	}

	table := versionBlock(fmt.Sprintf("%04x%04x", lang, unicodePage), textValue, nil, fields...)
	translation := le.AppendUint16(le.AppendUint16(nil, lang), unicodePage)

	// VS_FIXEDFILEINFO, identifying a Windows NT application.
	var fixed []byte
	for _, word := range []uint32{
		0xfeef04bd, 0x00010000, // signature and structure version
		0, 0, 0, 0, // file and product versions
		0x3f, 0, // valid flag bits and file flags
		0x00040004, 1, 0, // OS, type and subtype
		0, 0, // file date
	} {
		fixed = le.AppendUint32(fixed, word)
	}

	info := versionBlock("VS_VERSION_INFO", binaryValue, fixed,
		versionBlock("StringFileInfo", textValue, nil, table),
		versionBlock("VarFileInfo", textValue, nil, versionBlock("Translation", binaryValue, translation)),
	)
	// All length fields, including the outermost one, are WORDs.
	if len(info) > math.MaxUint16 {
		return nil, errors.New("winres: version information exceeds 65535 bytes")
	}
	return info, nil
}

// Each version block starts with the block size in bytes, value length
// (UTF-16 code units for text, bytes for binary) and type. Values and child
// blocks begin on DWORD boundaries. Padding between siblings belongs to the
// parent.
func versionBlock(key string, kind uint16, value []byte, children ...[]byte) []byte {
	n := len(value)
	if kind == 1 {
		n /= 2
	}
	block := make([]byte, 6)
	le.PutUint16(block[2:], uint16(n))
	le.PutUint16(block[4:], kind)
	block = append(block, wide(key)...)
	block = append(align(block), value...)
	for _, child := range children {
		block = append(align(block), child...)
	}
	le.PutUint16(block, uint16(len(block)))
	return block
}

func wide(s string) []byte {
	var data []byte
	for _, v := range utf16.Encode([]rune(s)) {
		data = le.AppendUint16(data, v)
	}
	return le.AppendUint16(data, 0)
}
