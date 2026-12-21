package iconcar

import "math"

// Each CoreUI rendition has a fixed header, a sequence of type-length-value
// attributes, and a payload. FourCCs are written in their on-disk order.
type attributes []byte

func (a *attributes) add(kind uint32, data []byte) {
	*a = append(*a, words(kind, uint32(len(data)))...)
	*a = append(*a, data...)
}

func rendition(a asset, layout, size uint32, format string, attrs attributes, body []byte) []byte {
	header := make([]byte, 184)
	copy(header, "ISTC")
	copy(header[4:], words(1, 0, size, size, 100)) // version, flags, dimensions, 1x
	copy(header[24:], format)
	if a == art {
		header[28] = 1 // sRGB
	}
	le.PutUint32(header[36:], layout)
	copy(header[40:168], a.name)
	copy(header[168:], words(uint32(len(attrs)), 1, 0, uint32(len(body))))
	return append(append(header, attrs...), body...)
}

const one = 0x3f800000 // float32(1)

func bitmapData(compressed []byte) []byte {
	var attrs attributes
	attrs.add(1001, words(1, 0, 0, Size, Size))       // slice
	attrs.add(1003, words(1, 0, 0, 0, 0, Size, Size)) // destination
	attrs.add(1004, words(0, one))                    // compositing
	attrs.add(1006, words(1))                         // orientation
	attrs.add(1007, words(4*Size))                    // stride

	// A single LZFSE stream, with no per-row or chunk table.
	body := append([]byte("MLEC"), words(0, 4, uint32(len(compressed)))...)
	return rendition(art, 10, Size, "BGRA", attrs, append(body, compressed...))
}

func fill(a asset, layout uint32, body []byte) []byte {
	var attrs attributes
	attrs.add(1004, words(0, 0))
	attrs.add(1006, words(1))
	return rendition(a, layout, 0, "", attrs, body)
}

func colorData(a asset, rgb uint32) []byte {
	body := append([]byte("RLOC"), words(1, 1, 4)...) // sRGB, four components
	for _, v := range []byte{byte(rgb >> 16), byte(rgb >> 8), byte(rgb), 255} {
		body = le.AppendUint64(body, math.Float64bits(float64(v)/255))
	}
	return fill(a, 1009, body)
}

func gradientData() []byte {
	half := math.Float32bits(0.5)
	body := append([]byte("ARGG"), words(2, 1, 0, half, 0, half, one)...) // vertical, two stops
	for i, stop := range []asset{top, bottom} {
		body = append(body, words(math.Float32bits(float32(i)), uint32(len(stop.name)+1))...)
		body = append(body, stop.name...)
		body = append(body, 0)
	}
	return fill(face, 1021, body)
}

type layer struct {
	asset       asset
	inset, size uint32
	lit         bool
}

// The stack places the gradient and a foreground group on the canvas.
// Inside the group, the image is lit independently of the background.
func layers(a asset, children ...layer) []byte {
	count := uint32(len(children))
	refs, lighting, effects := words(count, 0), words(count, 0), words(count, 0)
	for _, child := range children {
		key := shorts(1, 85, 2, child.asset.part, 12, 1, 17, child.asset.id, 0, 0)
		refs = append(refs, words(0, child.inset, child.inset, child.size, child.size, 0, one, uint32(len(key)))...)
		refs = append(refs, key...)
		light := make([]byte, 13)
		if child.lit {
			light[0], light[8] = 1, 1
		}
		lighting = append(lighting, light...)
		if child.asset == foreground {
			// Specular highlight and neutral shadow at 35% opacity.
			effects = append(effects, words(1, 0, 3, math.Float32bits(.35), 0)...)
		} else {
			effects = append(effects, make([]byte, 20)...)
		}
	}
	var layout, size uint32 = 1019, Size
	uti := "public.layeredimage\x00"
	if a == foreground {
		layout, size, uti = 1020, 0, "public.layeredgroup\x00"
	}
	var attrs attributes
	attrs.add(1012, refs)
	attrs.add(1020, lighting)
	attrs.add(1021, effects)
	attrs.add(1004, words(0, one))
	attrs.add(1005, append(words(uint32(len(uti)), 0), uti...))
	attrs.add(1006, words(1))
	return rendition(a, layout, size, "ATAD", attrs, append([]byte("DWAR"), words(0, 0)...))
}
