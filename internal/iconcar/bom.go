package iconcar

import (
	"bytes"
	"encoding/binary"
	"slices"
)

// A .car is a BOMStore of numbered blocks (0 is reserved). The variables
// table maps names to block numbers, the index maps numbers to file ranges.
// The container is big-endian, the CoreUI data inside it little-endian.
type store struct {
	blocks [][]byte
	names  []byte
	count  uint32
}

var be = binary.BigEndian

func (s *store) block(data []byte) uint32 {
	s.blocks = append(s.blocks, data)
	return uint32(len(s.blocks))
}

func (s *store) put(name string, data []byte) {
	s.names = be.AppendUint32(s.names, s.block(data))
	s.names = append(s.names, byte(len(name)))
	s.names = append(s.names, name...)
	s.count++
}

type entry struct{ key, value []byte }

// All four indexes for one icon fit in single leaf pages. Keys are
// compared bytewise. The bitmap index stores its integer keys inline.
func (s *store) tree(name string, entries []entry, keySize uint32) {
	slices.SortFunc(entries, func(a, b entry) int { return bytes.Compare(a.key, b.key) })
	pageSize := 4096
	if name == "BITMAPKEYS" {
		pageSize = 1024
	}
	page := make([]byte, pageSize)
	be.PutUint16(page, 1) // leaf
	be.PutUint16(page[2:], uint16(len(entries)))
	for i, e := range entries {
		p := page[12+i*8:] // skip the previous and next leaf links
		be.PutUint32(p, s.block(e.value))
		if name == "BITMAPKEYS" {
			copy(p[4:8], e.key)
		} else {
			be.PutUint32(p[4:], s.block(e.key))
		}
		// A fixed-width key tree also stores the sorted keys contiguously
		// after the block numbers, for binary search within the page.
		if name == "RENDITIONS" {
			copy(page[16+8*len(entries)+i*int(keySize):], e.key)
		}
	}
	header := make([]byte, 29)
	copy(header, "tree")
	be.PutUint32(header[4:], 1)
	be.PutUint32(header[8:], s.block(page))
	be.PutUint32(header[12:], uint32(len(page)))
	be.PutUint32(header[16:], uint32(len(entries)))
	if name == "BITMAPKEYS" {
		header[20] = 1
	}
	be.PutUint32(header[21:], keySize)
	s.put(name, header)
}

func (s *store) bytes() []byte {
	data := make([]byte, 512)
	copy(data, "BOMStore")
	be.PutUint32(data[8:], 1)
	be.PutUint32(data[12:], uint32(len(s.blocks)))

	index := be.AppendUint32(nil, uint32(len(s.blocks)+1))
	index = be.AppendUint64(index, 0)
	for _, block := range s.blocks {
		index = be.AppendUint32(index, uint32(len(data)))
		index = be.AppendUint32(index, uint32(len(block)))
		data = append(data, block...)
		data = append(data, make([]byte, -len(data)&15)...)
	}
	index = be.AppendUint32(index, 0) // no free blocks

	be.PutUint32(data[24:], uint32(len(data)))
	be.PutUint32(data[28:], uint32(4+len(s.names)))
	data = be.AppendUint32(data, s.count)
	data = append(data, s.names...)
	data = append(data, make([]byte, -len(data)&15)...)
	be.PutUint32(data[16:], uint32(len(data)))
	be.PutUint32(data[20:], uint32(len(index)))
	return append(data, index...)
}
