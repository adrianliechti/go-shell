package shell

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"strings"
)

// What Media Foundation's decoders take of a MediaTrack's samples (the
// Windows video backend): H.264 and HEVC in Annex B, with their parameter
// sets before every key frame, and AAC's AudioSpecificConfig.

// mfCodec is how Media Foundation names a track's codec: its media
// subtype's FOURCC or wave format tag.
type mfCodec struct {
	video   bool
	subtype uint32
	annexB  bool // H.264 or HEVC: length-prefixed NAL units to Annex B
}

func mfCodecOf(codec string) (mfCodec, bool) {
	is := func(name string) bool {
		suffix, ok := strings.CutPrefix(codec, name)
		return ok && (suffix == "" || len(suffix) > 1 && suffix[0] == '.')
	}
	switch {
	case is("avc1") || is("avc3"):
		return mfCodec{video: true, subtype: fourCC("H264"), annexB: true}, true
	case is("hvc1") || is("hev1"):
		return mfCodec{video: true, subtype: fourCC("HEVC"), annexB: true}, true
	case is("vp09"):
		return mfCodec{video: true, subtype: fourCC("VP90")}, true
	case is("av01"):
		return mfCodec{video: true, subtype: fourCC("AV01")}, true
	case is("mp4a.40") || codec == "mp4a.66" || codec == "mp4a.67" || codec == "mp4a.68":
		return mfCodec{subtype: 0x1610}, true // WAVE_FORMAT_MPEG_HEAAC
	case codec == "mp3" || strings.EqualFold(codec, "mp4a.69") || strings.EqualFold(codec, "mp4a.6b"):
		return mfCodec{subtype: 0x0055}, true // WAVE_FORMAT_MPEGLAYER3
	case codec == "opus":
		return mfCodec{subtype: 0x704F}, true // WAVE_FORMAT_OPUS
	}
	return mfCodec{}, false
}

func fourCC(s string) uint32 { return binary.LittleEndian.Uint32([]byte(s)) }

// parameterSets returns an avcC's or hvcC's parameter sets (HEVC's VPS,
// SPS and PPS, in order) as Annex B, and the size of its samples' NAL
// unit lengths.
func parameterSets(codec string, config []byte) (annexB []byte, lengthSize int) {
	start := []byte{0, 0, 0, 1}
	switch {
	case strings.HasPrefix(codec, "avc"):
		if len(config) < 7 {
			return nil, 4
		}
		lengthSize = int(config[4]&3) + 1
		b := config[5:]
		for _, count := range []int{int(b[0] & 0x1F), -1} {
			if count < 0 { // the PPS count follows the SPSs
				if len(b) < 1 {
					break
				}
				count, b = int(b[0]), b[1:]
			} else {
				b = b[1:]
			}
			for i := 0; i < count && len(b) >= 2; i++ {
				n := int(binary.BigEndian.Uint16(b))
				if len(b) < 2+n {
					return annexB, lengthSize
				}
				annexB = append(append(annexB, start...), b[2:2+n]...)
				b = b[2+n:]
			}
		}
	case strings.HasPrefix(codec, "hvc") || strings.HasPrefix(codec, "hev"):
		if len(config) < 23 {
			return nil, 4
		}
		lengthSize = int(config[21]&3) + 1
		b := config[23:]
		for arrays := int(config[22]); arrays > 0 && len(b) >= 3; arrays-- {
			count := int(binary.BigEndian.Uint16(b[1:]))
			b = b[3:]
			for i := 0; i < count && len(b) >= 2; i++ {
				n := int(binary.BigEndian.Uint16(b))
				if len(b) < 2+n {
					return annexB, lengthSize
				}
				annexB = append(append(annexB, start...), b[2:2+n]...)
				b = b[2+n:]
			}
		}
	default:
		return nil, 4
	}
	return annexB, lengthSize
}

// toAnnexB converts a sample's length-prefixed NAL units to Annex B,
// after prefix (the parameter sets, for a key frame).
func toAnnexB(data []byte, lengthSize int, prefix []byte) []byte {
	if lengthSize < 1 || lengthSize > 4 {
		return nil
	}
	out := make([]byte, 0, len(prefix)+len(data)+16)
	out = append(out, prefix...)
	for len(data) >= lengthSize {
		n := 0
		for _, c := range data[:lengthSize] {
			n = n<<8 | int(c)
		}
		data = data[lengthSize:]
		if n < 0 || n > len(data) {
			n = len(data)
		}
		out = append(append(out, 0, 0, 0, 1), data[:n]...)
		data = data[n:]
	}
	return out
}

// audioSpecificConfig returns the AAC AudioSpecificConfig of an
// ES_Descriptor (its DecoderSpecificInfo); nil without one.
func audioSpecificConfig(esds []byte) []byte {
	descriptor := func(b []byte) (tag byte, body, rest []byte, ok bool) {
		if len(b) < 2 {
			return 0, nil, nil, false
		}
		tag, b = b[0], b[1:]
		n := 0
		for i := 0; i < 4 && len(b) > 0; i++ {
			c := b[0]
			b = b[1:]
			n = n<<7 | int(c&0x7F)
			if c&0x80 == 0 {
				if n > len(b) {
					break
				}
				return tag, b[:n], b[n:], true
			}
		}
		return 0, nil, nil, false
	}
	tag, es, _, ok := descriptor(esds)
	if !ok || tag != 3 || len(es) < 3 {
		return nil
	}
	flags := es[2]
	es = es[3:]
	if flags&0x80 != 0 && len(es) >= 2 { // streamDependenceFlag
		es = es[2:]
	}
	if flags&0x40 != 0 && len(es) >= 1 { // URL_Flag
		es = es[min(len(es), 1+int(es[0])):]
	}
	if flags&0x20 != 0 && len(es) >= 2 { // OCRstreamFlag
		es = es[2:]
	}
	tag, dc, _, ok := descriptor(es)
	if !ok || tag != 4 || len(dc) < 13 {
		return nil
	}
	tag, asc, _, ok := descriptor(dc[13:])
	if !ok || tag != 5 {
		return nil
	}
	return asc
}

// aacUserData is MF_MT_USER_DATA of an AAC media type: what follows the
// WAVEFORMATEX in HEAACWAVEINFO (raw AAC, profile and level unknown),
// then the AudioSpecificConfig.
func aacUserData(asc []byte) []byte {
	out := []byte{0, 0, 0xFE, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	return append(out, asc...)
}

// mfTime converts a time in timescale units to Media Foundation's 100 ns.
func mfTime(v int64, timescale uint32) int64 {
	if timescale == 0 {
		return 0
	}
	return v/int64(timescale)*10_000_000 + v%int64(timescale)*10_000_000/int64(timescale)
}

// mediaTime is mfTime's inverse. It is exact for timescales up to 5 MHz.
func mediaTime(v int64, timescale uint32) int64 {
	const second = 10_000_000
	whole, part := v/second, v%second*int64(timescale)
	half := int64(second / 2)
	if part < 0 {
		half = -half
	}
	return whole*int64(timescale) + (part+half)/second
}

// avcSample converts an H.264 access unit in Annex B to one of 4-byte
// lengths, without its parameter sets and delimiters. config is its avcC,
// nil unless it has parameter sets.
func avcSample(annexB []byte) (data, config []byte, key bool) {
	var sps, pps []byte
	for _, u := range splitAnnexB(annexB) {
		switch u[0] & 0x1F {
		case 7:
			sps = u
			continue
		case 8:
			pps = u
			continue
		case 9:
			continue
		case 5:
			key = true
		}
		data = append(binary.BigEndian.AppendUint32(data, uint32(len(u))), u...)
	}
	if len(sps) < 4 || len(sps) > 0xFFFF || len(pps) == 0 || len(pps) > 0xFFFF {
		return data, nil, key
	}
	config = []byte{1, sps[1], sps[2], sps[3], 0xFF, 0xE1}
	config = append(binary.BigEndian.AppendUint16(config, uint16(len(sps))), sps...)
	config = append(binary.BigEndian.AppendUint16(append(config, 1), uint16(len(pps))), pps...)
	if sps[1] == 100 { // High: 4:2:0, 8 bits
		config = append(config, 0xFD, 0xF8, 0xF8, 0)
	}
	return data, config, key
}

// splitAnnexB returns the NAL units between start codes.
func splitAnnexB(b []byte) (units [][]byte) {
	start := []byte{0, 0, 1}
	_, b, ok := bytes.Cut(b, start)
	for ok {
		var u []byte
		u, b, ok = bytes.Cut(b, start)
		// Strip trailing zeros, including the next start code's first.
		if u = bytes.TrimRight(u, "\x00"); len(u) > 0 {
			units = append(units, u)
		}
	}
	return units
}

// pictureType is an NV12 or P010 media type.
type pictureType struct {
	width, height, stride int // of what the buffers hold
	bytes                 int // per sample
	crop                  image.Rectangle
}

// pixels copies the displayed part of a padded NV12 or P010 buffer.
// Check the end of the last cropped UV row before allocating either plane.
func (t pictureType) pixels(data []byte) (MediaFrame, error) {
	w, h := t.crop.Dx(), t.crop.Dy()
	row := (w + 1) / 2 * 2 * t.bytes
	left := t.crop.Min.X * t.bytes
	topUV := t.height + t.crop.Min.Y/2
	rowsUV := (h + 1) / 2
	if t.stride < left+row || len(data) < left+row || (len(data)-left-row)/t.stride < topUV+rowsUV-1 {
		return MediaFrame{}, fmt.Errorf("shell: %d bytes for a picture of %d×%d", len(data), t.width, t.height)
	}
	f := MediaFrame{Width: w, Height: h, Stride: row, Depth: 8, Pix: make([]byte, row*(h+rowsUV))}
	if t.bytes == 2 {
		f.Depth = 10
	}
	for y := range h {
		copy(f.Pix[y*row:][:w*t.bytes], data[(t.crop.Min.Y+y)*t.stride+left:])
	}
	for y := range rowsUV {
		copy(f.Pix[(h+y)*row:][:row], data[(topUV+y)*t.stride+left:])
	}
	return f, nil
}
