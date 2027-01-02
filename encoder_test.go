package shell

import (
	"bytes"
	"errors"
	"math"
	"testing"
)

// What the encoder makes, the decoder reads back: pictures of 96×64, each
// brighter than the one before.
func TestEncoder(t *testing.T) {
	if !CanEncode("avc1.42e01f") {
		t.Skip("no encoder here")
	}
	for _, codec := range []string{"avc1.42e01f", "avc1.4d401f", "avc1.64001f"} {
		t.Run(codec, func(t *testing.T) {
			const w, h, stride, count = 96, 64, 112, 10
			e, err := NewEncoder(EncoderOptions{Codec: codec, Width: w, Height: h, Timescale: 1_000_000, Bitrate: 2_000_000, Framerate: 30, LowLatency: true})
			if err != nil {
				t.Fatal(err)
			}
			defer e.Close()
			if _, err := e.Encode(MediaFrame{Width: 32, Height: 32, Stride: 32, Depth: 8, Pix: make([]byte, 32*48)}, false); err == nil {
				t.Error("a picture of another size was encoded")
			}
			if _, err := e.Encode(MediaFrame{Width: w, Height: h, Stride: math.MaxInt, Depth: 8}, false); err == nil {
				t.Error("an overflowing stride was accepted")
			}
			last := (h+h/2-1)*stride + w // no padding after the last UV row
			if _, err := e.Encode(MediaFrame{Width: w, Height: h, Stride: stride, Depth: 8, Pix: make([]byte, last-1)}, false); err == nil {
				t.Error("an incomplete final row was accepted")
			}
			var samples []MediaSample
			for n := range count {
				f := MediaFrame{PTS: int64(n) * 33333, Width: w, Height: h, Stride: stride, Depth: 8}
				f.Pix = bytes.Repeat([]byte{byte(40 + 12*n)}, stride*h)
				f.Pix = append(f.Pix, bytes.Repeat([]byte{90, 150}, stride*h/4)...)
				if n%2 != 0 {
					f.Pix = f.Pix[:last]
				}
				got, err := e.Encode(f, n == 6)
				if err != nil {
					t.Fatal(err)
				}
				samples = append(samples, got...)
			}
			rest, err := e.Flush()
			if err != nil {
				t.Fatal(err)
			}
			samples = append(samples, rest...)
			if len(samples) != count {
				t.Fatalf("%d samples of %d pictures", len(samples), count)
			}
			for i, s := range samples {
				if s.PTS != int64(i)*33333 || s.Sync != (i == 0 || i == 6) {
					t.Errorf("sample %d: at %d, key %v", i, s.PTS, s.Sync)
				}
			}
			config := e.Config()
			if len(config) == 0 {
				t.Fatal("no decoder configuration")
			}
			clear(config)
			if bytes.Equal(config, e.Config()) {
				t.Fatal("Config returned the encoder's own buffer")
			}
			d, err := NewDecoder(MediaTrack{Video: true, Codec: codec, Config: e.Config(), Timescale: 1_000_000, Width: w, Height: h}, DecoderOptions{})
			if err != nil {
				t.Fatalf("decoder for % x: %v", e.Config(), err)
			}
			defer d.Close()
			frames := decodeClip(t, d, samples)
			if len(frames) != count {
				t.Fatalf("%d pictures decoded", len(frames))
			}
			for i, f := range frames {
				if f.Width != w || f.Height != h {
					t.Fatalf("picture of %d×%d", f.Width, f.Height)
				}
				y, uv := int(f.Pix[32*f.Stride+48]), f.Pix[(h+16)*f.Stride+48:]
				if want := 40 + 12*i; y < want-5 || y > want+5 || uv[0] < 85 || uv[0] > 95 || uv[1] < 145 || uv[1] > 155 {
					t.Errorf("picture %d: Y %d, want %d; U %d, V %d", i, y, want, uv[0], uv[1])
				}
			}
		})
	}
}

func TestEncoderErrors(t *testing.T) {
	for _, codec := range []string{"hvc1.1.6.L93.B0", "avc1", "avc1.6e001f", "avc1.zz001f"} {
		if CanEncode(codec) {
			t.Errorf("encodes %s", codec)
		}
		if _, err := NewEncoder(EncoderOptions{Codec: codec, Width: 16, Height: 16, Timescale: 1}); !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("%s: %v", codec, err)
		}
	}
	if _, err := NewEncoder(EncoderOptions{Codec: "avc1.42e01f", Width: 15, Height: 16, Timescale: 1}); err == nil {
		t.Error("an odd size was taken")
	}
}

func TestAVCSample(t *testing.T) {
	sps, pps, idr := []byte{0x67, 66, 0xe0, 31, 1}, []byte{0x68, 2}, []byte{0x65, 3, 4}
	var unit []byte
	for _, u := range [][]byte{{0x09, 0xF0}, sps, pps, idr} {
		unit = append(append(unit, 0, 0, 0, 1), u...)
	}
	data, config, key := avcSample(append(unit, 0, 0))
	if !key || !bytes.Equal(data, []byte{0, 0, 0, 3, 0x65, 3, 4}) {
		t.Errorf("sample % x, key %v", data, key)
	}
	sets, n := parameterSets("avc1", config)
	if want := []byte{0, 0, 0, 1, 0x67, 66, 0xe0, 31, 1, 0, 0, 0, 1, 0x68, 2}; n != 4 || !bytes.Equal(sets, want) {
		t.Errorf("parameter sets % x", sets)
	}
	if _, config, key := avcSample([]byte{0, 0, 1, 0x41, 9}); config != nil || key {
		t.Error("a delta frame has a configuration")
	}
}
