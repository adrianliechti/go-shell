package shell

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
)

// testTrack is testdata/h264.json: a second of red 64×48 H.264 with B
// frames, as MediaTrack and MediaSamples.
func testTrack(t *testing.T) (MediaTrack, []MediaSample) {
	t.Helper()
	b, err := os.ReadFile("testdata/h264.json")
	if err != nil {
		t.Fatal(err)
	}
	var clip struct {
		MediaTrack
		Samples []MediaSample
	}
	if err := json.Unmarshal(b, &clip); err != nil {
		t.Fatal(err)
	}
	clip.MediaTrack.Video = true
	return clip.MediaTrack, clip.Samples
}

func TestMFConversions(t *testing.T) {
	track, samples := testTrack(t)
	if c, ok := mfCodecOf(track.Codec); !ok || !c.video || !c.annexB || c.subtype != 0x34363248 {
		t.Fatalf("mfCodecOf(%s) = %+v", track.Codec, c)
	}
	sets, lengthSize := parameterSets(track.Codec, track.Config)
	if lengthSize != 4 || !bytes.HasPrefix(sets, []byte{0, 0, 0, 1, 0x67}) || bytes.Count(sets, []byte{0, 0, 0, 1}) != 2 {
		t.Fatalf("parameter sets % x (%d)", sets, lengthSize)
	}
	key := toAnnexB(samples[0].Data, lengthSize, sets)
	if !bytes.HasPrefix(key, sets) || len(key) != len(sets)+len(samples[0].Data) {
		t.Fatalf("key frame: %d bytes", len(key))
	}
	// Every NAL unit's length became a start code.
	var units int
	for b := samples[0].Data; len(b) >= 4; units++ {
		n := int(b[0])<<24 | int(b[1])<<16 | int(b[2])<<8 | int(b[3])
		b = b[4+n:]
	}
	if got := bytes.Count(key[len(sets):], []byte{0, 0, 0, 1}); got < units {
		t.Errorf("%d start codes for %d NAL units", got, units)
	}

	esds := []byte{3, 0x19, 0, 1, 0, 4, 0x11, 0x40, 0x15, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 5, 2, 0x12, 0x10, 6, 1, 2}
	if asc := audioSpecificConfig(esds); !bytes.Equal(asc, []byte{0x12, 0x10}) {
		t.Errorf("AudioSpecificConfig = % x", asc)
	}
	if ud := aacUserData([]byte{0x12, 0x10}); len(ud) != 14 || ud[2] != 0xFE || ud[12] != 0x12 {
		t.Errorf("user data = % x", ud)
	}
	for _, c := range []struct {
		v    int64
		ts   uint32
		want int64
	}{{1, 30, 333333}, {90000, 90000, 10_000_000}, {-3, 1000, -30000}, {1 << 40, 1_000_000, 1 << 40 * 10}} {
		if got := mfTime(c.v, c.ts); got != c.want {
			t.Errorf("mfTime(%d, %d) = %d, want %d", c.v, c.ts, got, c.want)
		}
	}
	for _, ts := range []uint32{1, 30, 15360, 44100, 48000, 90000, 1_000_000} {
		for _, v := range []int64{0, 1, 2, 1023, 90001, 1<<30 + 7, -1, -1024} {
			if got := mediaTime(mfTime(v, ts), ts); got != v {
				t.Errorf("mediaTime of %d/%d = %d", v, ts, got)
			}
		}
	}
	for codec, subtype := range map[string]uint32{"hvc1.1.6.L93.B0": 0x43564548, "vp09.00.10.08": 0x30395056, "av01.0.04M.08": 0x31305641, "mp4a.40.2": 0x1610, "mp3": 0x55, "opus": 0x704F} {
		if c, ok := mfCodecOf(codec); !ok || c.subtype != subtype {
			t.Errorf("mfCodecOf(%s) = %+v", codec, c)
		}
	}
}
