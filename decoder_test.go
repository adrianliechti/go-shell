package shell

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
)

type testClip struct {
	MediaTrack
	Samples []MediaSample
}

// testClips are testdata/clips.json, made with ffmpeg. The videos are
// twelve pictures of 66×50 (VP9's and AV1's are larger: Apple's hardware
// decodes none below 64×64), each brighter than the one before (Y is
// 40+12n), with U 90 on the left and 160 on the right, and V 110 at the
// top and 150 at the bottom; H.264's and HEVC's have B frames. The audio is
// 0.3 s of a 440 Hz sine, 48 kHz stereo.
func testClips(t *testing.T) map[string]testClip {
	t.Helper()
	b, err := os.ReadFile("testdata/clips.json")
	if err != nil {
		t.Fatal(err)
	}
	var clips map[string]testClip
	if err := json.Unmarshal(b, &clips); err != nil {
		t.Fatal(err)
	}
	return clips
}

// decodeClip decodes samples and flushes.
func decodeClip(t *testing.T, d *Decoder, samples []MediaSample) (frames []MediaFrame) {
	t.Helper()
	for i, s := range samples {
		got, err := d.Decode(s)
		if err != nil {
			t.Fatalf("sample %d: %v", i, err)
		}
		frames = append(frames, got...)
	}
	rest, err := d.Flush()
	if err != nil {
		t.Fatal(err)
	}
	return append(frames, rest...)
}

func needDecoder(t *testing.T, codec string) {
	t.Helper()
	if CanDecode(codec) {
		return
	}
	always := []string{"avc1", "hvc1", "mp4a", "opus", "mp3"}
	switch runtime.GOOS {
	case "windows":
		always = []string{"avc1", "mp4a", "opus", "mp3"}
	case "darwin":
	default:
		always = nil
	}
	for _, c := range always {
		if strings.HasPrefix(codec, c) {
			t.Fatalf("no decoder for %s", codec)
		}
	}
	t.Skipf("no decoder for %s here", codec)
}

func TestDecoderPictures(t *testing.T) {
	clips := testClips(t)
	for _, name := range []string{"h264", "h264live", "hevc", "hevc10", "vp9", "av1"} {
		t.Run(name, func(t *testing.T) {
			c := clips[name]
			needDecoder(t, c.Codec)
			d, err := NewDecoder(c.MediaTrack, DecoderOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			for range 2 { // (after a flush, it decodes again)
				frames := decodeClip(t, d, c.Samples)
				checkPictures(t, c, frames, d.Ordered())
			}
		})
	}
}

func checkPictures(t *testing.T, c testClip, frames []MediaFrame, ordered bool) {
	t.Helper()
	if len(frames) != len(c.Samples) {
		t.Fatalf("%d pictures of %d samples", len(frames), len(c.Samples))
	}
	if ordered != slices.IsSortedFunc(frames, func(a, b MediaFrame) int { return int(a.PTS - b.PTS) }) && ordered {
		t.Error("pictures out of order")
	}
	for i, f := range frames {
		if !ordered && f.PTS != c.Samples[i].PTS {
			t.Errorf("picture %d is at %d, its sample at %d", i, f.PTS, c.Samples[i].PTS)
		}
		if f.Width != c.Width || f.Height != c.Height || len(f.Pix) != f.Stride*(f.Height+(f.Height+1)/2) {
			t.Fatalf("picture of %d×%d, stride %d, %d bytes", f.Width, f.Height, f.Stride, len(f.Pix))
		}
		at := func(x, y int) int { // in 8 bits
			switch f.Depth {
			case 8:
				return int(f.Pix[y*f.Stride+x])
			case 10:
				return int(f.Pix[y*f.Stride+2*x+1])
			}
			t.Fatalf("depth %d", f.Depth)
			return 0
		}
		n := int(f.PTS / 512)
		near := func(what string, got, want int) {
			if got < want-4 || got > want+4 {
				t.Errorf("picture %d: %s is %d, want %d", n, what, got, want)
			}
		}
		w, h := c.Width, c.Height
		for _, p := range [][2]int{{0, 0}, {8, 8}, {w - 1, 0}, {0, h - 1}, {w - 1, h - 1}} {
			near("Y", at(p[0], p[1]), 40+12*n)
			u, v := 90, 110
			if p[0] > w/2 {
				u = 160
			}
			if p[1] > h/2 {
				v = 150
			}
			x, y := p[0]/2*2, f.Height+p[1]/2
			near("U", at(x, y), u)
			near("V", at(x+1, y), v)
		}
	}
}

// Without B frames, each picture comes with its sample.
func TestDecoderLowLatency(t *testing.T) {
	clips := testClips(t)
	for _, name := range []string{"h264live", "vp9", "av1"} {
		t.Run(name, func(t *testing.T) {
			c := clips[name]
			needDecoder(t, c.Codec)
			d, err := NewDecoder(c.MediaTrack, DecoderOptions{LowLatency: true})
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			for i, s := range c.Samples {
				got, err := d.Decode(s)
				if err != nil {
					t.Fatal(err)
				}
				if len(got) != 1 || got[0].PTS != s.PTS {
					t.Fatalf("sample %d: %d pictures", i, len(got))
				}
			}
		})
	}
}

func TestDecoderPreroll(t *testing.T) {
	c := testClips(t)["h264"]
	needDecoder(t, c.Codec)
	d, err := NewDecoder(c.MediaTrack, DecoderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	hidden := 0
	for i := range c.Samples {
		if c.Samples[i].PTS < 5*512 {
			c.Samples[i].Preroll = true
			hidden++
		}
	}
	if got := decodeClip(t, d, c.Samples); len(got) != len(c.Samples)-hidden {
		t.Errorf("%d pictures, want %d", len(got), len(c.Samples)-hidden)
	}
}

func TestDecoderAudio(t *testing.T) {
	clips := testClips(t)
	for _, name := range []string{"aac", "opus", "opus10", "mp3"} {
		t.Run(name, func(t *testing.T) {
			c := clips[name]
			needDecoder(t, c.Codec)
			d, err := NewDecoder(c.MediaTrack, DecoderOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			var left, right []float32
			for _, f := range decodeClip(t, d, c.Samples) {
				if f.SampleRate != 48000 || f.Channels != 2 || len(f.Samples)%2 != 0 {
					t.Fatalf("audio of %v Hz, %d channels, %d samples", f.SampleRate, f.Channels, len(f.Samples))
				}
				n := len(f.Samples) / 2
				left, right = append(left, f.Samples[:n]...), append(right, f.Samples[n:]...)
			}
			if len(left) < 48000*25/100 || len(left) > 48000*40/100 {
				t.Errorf("%d frames of 0.3 s", len(left))
			}
			// The middle is the sine: its strength, and how often it crosses 0.
			for _, ch := range [][]float32{left, right} {
				mid := ch[len(ch)/2-2400:][:4800]
				sum, crossings := 0.0, 0
				for i, v := range mid {
					sum += float64(v) * float64(v)
					if i > 0 && (v < 0) != (mid[i-1] < 0) {
						crossings++
					}
				}
				if rms := math.Sqrt(sum / 4800); rms < 0.04 || rms > 0.2 {
					t.Errorf("RMS %v", rms)
				}
				if crossings < 85 || crossings > 91 { // 440 Hz for 0.1 s: 88
					t.Errorf("%d zero crossings", crossings)
				}
			}
		})
	}
}

// A stream can alternate packet durations. The converter must preserve
// both the start of the stream and the first samples after each change.
func TestDecoderOpusPacketLengths(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("AudioToolbox")
	}
	clips := testClips(t)
	d, err := NewDecoder(clips["opus"].MediaTrack, DecoderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for range 2 {
		var pts int64
		for i, name := range []string{"opus", "opus", "opus10", "opus10", "opus", "opus10"} {
			s := clips[name].Samples[i]
			s.PTS = pts
			n := opusFrames(s.Data)
			got, err := d.Decode(s)
			if err != nil || len(got) != 1 {
				t.Fatalf("%s packet %d gave %d outputs: %v", name, i, len(got), err)
			}
			f := got[0]
			if f.PTS != pts || f.Channels != 2 || len(f.Samples) != n*2 {
				t.Errorf("%s packet %d: got %d samples at %d, want %d at %d", name, i, len(f.Samples), f.PTS, n*2, pts)
			}
			pts += int64(n)
		}
		if _, err := d.Flush(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDecoderErrors(t *testing.T) {
	if _, err := NewDecoder(MediaTrack{Video: true, Codec: "avc1.64001f"}, DecoderOptions{}); err == nil {
		t.Error("track without timescale")
	}
	if _, err := NewDecoder(MediaTrack{Video: true, Codec: "theora", Timescale: 1000, Width: 16, Height: 16}, DecoderOptions{}); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("theora: %v", err)
	}
	for _, bad := range []string{"theora", "avc10", "avc1.", "avc1\x00extra", "mp4a.400"} {
		if CanDecode(bad) {
			t.Errorf("decodes %q", bad)
		}
	}
	c := testClips(t)["h264"]
	needDecoder(t, c.Codec)
	d, err := NewDecoder(c.MediaTrack, DecoderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := d.Decode(MediaSample{}); err != nil || got != nil {
		t.Errorf("an empty sample: %v, %v", got, err)
	}
	d.Close()
	d.Close()
	if _, err := d.Decode(c.Samples[0]); !errors.Is(err, ErrDecoderClosed) {
		t.Errorf("after Close: %v", err)
	}
}

func TestCodecHeaders(t *testing.T) {
	clips := testClips(t)
	for name, want := range map[string]int{"h264": 8, "hevc": 8, "hevc10": 10, "vp9": 8, "av1": 8} {
		if got := configDepth(clips[name].Codec, clips[name].Config); got != want {
			t.Errorf("%s: %d bits, want %d", name, got, want)
		}
	}
	// The same High 10 profile can carry 8 or 10 bit samples, even
	// without the optional bit depths at the end of the avcC.
	c := []byte{1, 110, 0, 11, 0xff, 0xe1, 0, 7, 0x67, 110, 0, 11, 0xa6, 0xcd, 0x94}
	for i := 0; i < len(c); i++ {
		if got := configDepth("avc1.6e000b", c[:i]); got != 8 {
			t.Errorf("truncated avcC (%d bytes): %d bits", i, got)
		}
	}
	if got := configDepth("avc1.6e000b", c); got != 10 {
		t.Errorf("High 10: %d bits, want 10", got)
	}
	c[12] = 0xac
	if got := configDepth("avc3.6e000b", c); got != 8 {
		t.Errorf("High 10: %d bits, want 8", got)
	}
	for name, want := range map[string]int{"opus": 960, "opus10": 480} {
		if got := opusFrames(clips[name].Samples[3].Data); got != want {
			t.Errorf("%s: %d frames, want %d", name, got, want)
		}
	}
	for _, c := range []struct {
		packet []byte
		want   int
	}{{nil, 0}, {[]byte{0x03}, 0}, {[]byte{0x1b, 2}, 5760}, {[]byte{0x1b, 3}, 0}, {[]byte{0x01}, 960}} {
		if got := opusFrames(c.packet); got != c.want {
			t.Errorf("opusFrames(% x) = %d, want %d", c.packet, got, c.want)
		}
	}
}
