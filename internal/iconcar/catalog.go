// Package iconcar writes the single AppIcon asset used by macOS 26 and later.
// It implements just the CoreUI storage version 17 layout for a square icon, with
// one bitmap shared between the light, dark and tintable layer stacks.
package iconcar

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"image"
	"os/exec"
)

const (
	Name = "AppIcon"
	Size = 1024
	// Margin inside the system mask for a glyph and its shadow.
	inset = 40

	// CoreUI theme parts for named assets (element 85).
	bitmap   = 181
	color    = 217
	stack    = 245
	group    = 246
	gradient = 247
)

var (
	art        = asset{Name + "/Artwork", bitmap, 1}
	top        = asset{Name + "/Top", color, 2}
	bottom     = asset{Name + "/Bottom", color, 3}
	face       = asset{Name + "/Background", gradient, 4}
	foreground = asset{Name + "/Foreground", group, 5}
	icon       = asset{Name, stack, 6}
)

type asset struct {
	name     string
	part, id uint16
}

var le = binary.LittleEndian

func shorts(values ...uint16) []byte {
	var b []byte
	for _, v := range values {
		b = le.AppendUint16(b, v)
	}
	return b
}

func words(values ...uint32) []byte {
	var b []byte
	for _, v := range values {
		b = le.AppendUint32(b, v)
	}
	return b
}

// Encode receives an unmasked, square RGBA image. macOS supplies the
// corners and shadow. An opaque design covers the whole face, while a
// transparent mark sits on an appearance-specific gradient.
func Encode(img *image.RGBA, fullBleed bool) ([]byte, error) {
	if img.Bounds() != image.Rect(0, 0, Size, Size) || img.Stride != 4*Size || len(img.Pix) < 4*Size*Size {
		return nil, fmt.Errorf("iconcar: expected packed %dx%d RGBA", Size, Size)
	}

	// CoreUI stores premultiplied BGRA. compression_tool ships with macOS.
	pixels := bytes.Clone(img.Pix[:4*Size*Size])
	for i := 0; i < len(pixels); i += 4 {
		pixels[i], pixels[i+2] = pixels[i+2], pixels[i]
	}
	cmd := exec.Command("/usr/bin/compression_tool", "-encode", "-a", "lzfse")
	cmd.Stdin = bytes.NewReader(pixels)
	compressed, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("iconcar: compress artwork: %w", err)
	}
	return catalog(compressed, fullBleed), nil
}

func catalog(compressed []byte, fullBleed bool) []byte {
	var names, images, bitmaps []entry
	add := func(a asset, appearance uint16, data []byte) {
		// The packed key follows KEYFORMAT below.
		key := shorts(appearance, 85, a.part, a.id, 1)
		images = append(images, entry{key, data})
	}
	assets := []asset{art, icon}
	if !fullBleed {
		assets = append(assets, top, bottom, face, foreground)
	}
	for _, a := range assets {
		// The facet maps a name to three attribute/value pairs.
		names = append(names, entry{[]byte(a.name), shorts(0, 0, 3, 1, 85, 2, a.part, 17, a.id)})
		// One bitmap descriptor with all five attributes unconstrained.
		bitmaps = append(bitmaps, entry{be.AppendUint32(nil, uint32(a.id)), words(1, 0, 24, 5, 0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff, 2)})
	}
	add(art, 0, bitmapData(compressed))
	for _, mode := range []struct {
		appearance uint16
		start, end uint32
	}{
		{8, 0xffffff, 0xe9e9ed},  // light
		{1, 0x323c52, 0x141a26},  // dark
		{10, 0xffffff, 0xffffff}, // macOS supplies the tint
	} {
		id := mode.appearance
		if fullBleed {
			add(icon, id, layers(icon, layer{asset: art, size: Size}))
			continue
		}
		add(top, id, colorData(top, mode.start))
		add(bottom, id, colorData(bottom, mode.end))
		add(face, id, gradientData())
		add(foreground, id, layers(foreground, layer{asset: art, inset: inset, size: Size - 2*inset, lit: true}))
		add(icon, id, layers(icon, layer{asset: face}, layer{asset: foreground, lit: true}))
	}

	// CoreUI catalog header, schema 2. Identify the catalog by its content.
	header := make([]byte, 436)
	copy(header, "RATC")
	copy(header[4:], words(969, 17, 0, uint32(len(images))))
	copy(header[20:], "go-shell appbundle")
	h := sha256.New()
	for _, r := range images {
		h.Write(r.value)
	}
	copy(header[404:420], h.Sum(nil))
	copy(header[424:], words(2, 1, 1))

	meta := make([]byte, 1028)
	copy(meta, "META")
	copy(meta[260:], "26.0")
	copy(meta[516:], "macosx")
	copy(meta[772:], "go-shell appbundle")

	var s store
	s.put("CARHEADER", header)
	s.tree("RENDITIONS", images, 10)
	s.tree("FACETKEYS", names, 0xffffffff)
	// appearance, element, part, identifier, scale
	s.put("KEYFORMAT", append([]byte("tmfk"), words(0, 5, 7, 1, 2, 17, 12)...))
	s.tree("APPEARANCEKEYS", []entry{
		{[]byte("NSAppearanceNameSystem"), shorts(0)},
		{[]byte("NSAppearanceNameDarkAqua"), shorts(1)},
		{[]byte("NSAppearanceNameAqua"), shorts(8)},
		{[]byte("ISAppearanceTintable"), shorts(10)},
	}, 0xffffffff)
	s.put("EXTENDED_METADATA", meta)
	s.tree("BITMAPKEYS", bitmaps, 0)
	return s.bytes()
}
