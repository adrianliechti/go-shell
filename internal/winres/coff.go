package winres

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"fmt"
)

var le = binary.LittleEndian

func align(b []byte) []byte {
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

type resource struct {
	id       uint32
	children []resource
	data     []byte
}

func directory(id uint32, children ...resource) resource {
	return resource{id: id, children: children}
}

// The directory offsets in .rsrc are relative to the start of the section.
// Only the address in each IMAGE_RESOURCE_DATA_ENTRY is relative to the
// image and needs an ADDR32NB relocation from the linker.
type section struct {
	data   []byte
	leaves []leaf
}

type leaf struct {
	entry int // directory entry to fill in once all directories are laid out
	data  []byte
}

func (s *section) addDirectory(children []resource) uint32 {
	const subdirectory = 1 << 31
	start := len(s.data)
	s.data = append(s.data, make([]byte, 16+8*len(children))...)
	le.PutUint16(s.data[start+14:], uint16(len(children)))
	for i, child := range children {
		entry := start + 16 + i*8
		le.PutUint32(s.data[entry:], child.id)
		if child.children != nil {
			offset := s.addDirectory(child.children)
			le.PutUint32(s.data[entry+4:], subdirectory|offset)
		} else {
			s.leaves = append(s.leaves, leaf{entry, child.data})
		}
	}
	return uint32(start)
}

func (s *section) addData(relocType uint16) []pe.Reloc {
	start := len(s.data)
	s.data = append(s.data, make([]byte, 16*len(s.leaves))...)
	relocs := make([]pe.Reloc, len(s.leaves))
	for i, leaf := range s.leaves {
		offset := start + 16*i
		le.PutUint32(s.data[leaf.entry+4:], uint32(offset))
		le.PutUint32(s.data[offset:], uint32(len(s.data)))
		le.PutUint32(s.data[offset+4:], uint32(len(leaf.data)))
		relocs[i] = pe.Reloc{VirtualAddress: uint32(offset), Type: relocType}
		s.data = align(append(s.data, leaf.data...))
	}
	return relocs
}

// object emits one read-only COFF section and a single static symbol for
// its base. All relocations reference that symbol (index zero).
func object(arch string, resources []resource) ([]byte, error) {
	var machine, relocType uint16
	switch arch {
	case "amd64":
		machine, relocType = pe.IMAGE_FILE_MACHINE_AMD64, 3
	case "arm64":
		machine, relocType = pe.IMAGE_FILE_MACHINE_ARM64, 2
	default:
		return nil, fmt.Errorf("winres: unsupported Windows architecture %q", arch)
	}

	var s section
	s.addDirectory(resources)
	relocs := s.addData(relocType)

	header := pe.FileHeader{Machine: machine, NumberOfSections: 1, NumberOfSymbols: 1}
	raw := uint32(binary.Size(header) + binary.Size(pe.SectionHeader32{}))
	rsrc := pe.SectionHeader32{
		SizeOfRawData:        uint32(len(s.data)),
		PointerToRawData:     raw,
		PointerToRelocations: raw + uint32(len(s.data)),
		NumberOfRelocations:  uint16(len(relocs)),
		Characteristics:      pe.IMAGE_SCN_CNT_INITIALIZED_DATA | pe.IMAGE_SCN_MEM_READ,
	}
	copy(rsrc.Name[:], ".rsrc")
	header.PointerToSymbolTable = rsrc.PointerToRelocations + uint32(binary.Size(relocs))
	symbol := pe.COFFSymbol{Name: rsrc.Name, SectionNumber: 1, StorageClass: 3}

	var out bytes.Buffer
	// The final DWORD is the size of the empty COFF string table.
	for _, part := range []any{header, rsrc, s.data, relocs, symbol, uint32(4)} {
		if err := binary.Write(&out, le, part); err != nil {
			return nil, err
		}
	}
	return out.Bytes(), nil
}
