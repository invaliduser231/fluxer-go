package media

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/pion/rtp/codecs"
)

var videoCodecs = []Codec{VP8, VP9, H264, H265, AV1}

// clip returns the access units of a short encoded clip with a keyframe every 15 frames.
func clip(t testing.TB, codec Codec) [][]byte {
	t.Helper()
	name := map[Codec]string{VP8: "vp8.ivf", VP9: "vp9.ivf", AV1: "av1.ivf", H264: "clip.h264", H265: "clip.h265"}[codec]
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	var out [][]byte
	if filepath.Ext(name) == ".ivf" {
		for b = b[32:]; len(b) > 0; {
			n := int(binary.LittleEndian.Uint32(b))
			out = append(out, b[12:12+n])
			b = b[12+n:]
		}
	} else {
		delimiter := []byte{0, 0, 0, 1, 9}
		if codec == H265 {
			delimiter = []byte{0, 0, 0, 1, 35 << 1}
		}
		for _, au := range bytes.Split(b, delimiter)[1:] {
			out = append(out, concat(delimiter, au))
		}
	}
	if len(out) != 30 {
		t.Fatalf("%s has %d access units", name, len(out))
	}
	return out
}

// normal is the form an access unit has after transport.
func normal(codec Codec, au []byte) []byte {
	var out []byte
	switch codec {
	case AV1:
		for o := range obus(au) {
			if o.carried() {
				out = appendOBU(out, o, true)
			}
		}
	case H264, H265:
		for nal := range annexB(au) {
			out = append(append(out, startCode...), nal...)
		}
	default:
		return au
	}
	return out
}

func TestPacketizeRoundTrip(t *testing.T) {
	for _, codec := range videoCodecs {
		t.Run(codec.String(), func(t *testing.T) {
			for i, au := range clip(t, codec) {
				if got, want := isKeyframe(codec, au), i%15 == 0; got != want {
					t.Fatalf("frame %d: keyframe %t, want %t", i, got, want)
				}
				for _, size := range []int{60, 333, 1100, 1 << 15} {
					payloads, err := packetize(codec, au, au, size)
					if err != nil {
						t.Fatal(err)
					}
					for _, p := range payloads {
						if len(p) > size {
							t.Fatalf("payload of %d bytes, want at most %d", len(p), size)
						}
					}
					got, err := depacketize(codec, payloads)
					if err != nil {
						t.Fatal(err)
					}
					if codec == AV1 {
						got = sizeAV1(got)
					}
					if !bytes.Equal(got, normal(codec, au)) {
						t.Fatalf("frame %d at size %d changed", i, size)
					}
					first := &rtpPacket{payload: payloads[0]}
					if codec == AV1 {
						first.extensions = []extension{{extDependency, dependencyDescriptor(1, i%15 == 0, true, false)}}
					}
					if codec != H264 && codec != H265 && startsKeyframe(codec, first) != (i%15 == 0) {
						t.Fatalf("frame %d: the first packet is misjudged", i)
					}
				}
			}
		})
	}
}

// The payloads have to be readable for other implementations.
func TestPacketizeMatchesPion(t *testing.T) {
	size := 300
	for i, au := range clip(t, VP8) {
		payloads, _ := packetize(VP8, au, au, size)
		var got []byte
		for j, p := range payloads {
			d := new(codecs.VP8Packet)
			part, err := d.Unmarshal(p)
			if err != nil || d.IsPartitionHead(p) != (j == 0) {
				t.Fatalf("VP8 frame %d: %v", i, err)
			}
			got = append(got, part...)
		}
		if !bytes.Equal(got, au) {
			t.Fatalf("VP8 frame %d changed", i)
		}
	}
	for i, au := range clip(t, VP9) {
		payloads, _ := packetize(VP9, au, au, size)
		var got []byte
		for j, p := range payloads {
			d := new(codecs.VP9Packet)
			part, err := d.Unmarshal(p)
			if err != nil || d.B != (j == 0) || d.E != (j == len(payloads)-1) || d.P == (i%15 == 0) {
				t.Fatalf("VP9 frame %d: %+v, %v", i, d, err)
			}
			got = append(got, part...)
		}
		if !bytes.Equal(got, au) {
			t.Fatalf("VP9 frame %d changed", i)
		}
	}
	for i, au := range clip(t, H264) {
		payloads, _ := packetize(H264, au, au, size)
		d := new(codecs.H264Packet)
		var got []byte
		for _, p := range payloads {
			part, err := d.Unmarshal(p)
			if err != nil {
				t.Fatalf("H264 frame %d: %v", i, err)
			}
			got = append(got, part...)
		}
		if !bytes.Equal(got, normal(H264, au)) {
			t.Fatalf("H264 frame %d changed", i)
		}
	}
	for i, au := range clip(t, AV1) {
		payloads, _ := packetize(AV1, au, au, size)
		d := new(codecs.AV1Depacketizer)
		var got []byte
		for _, p := range payloads {
			part, err := d.Unmarshal(p)
			if err != nil {
				t.Fatalf("AV1 frame %d: %v", i, err)
			}
			got = append(got, part...)
		}
		if !bytes.Equal(got, normal(AV1, au)) {
			t.Fatalf("AV1 frame %d changed", i)
		}
	}
}

// Encrypted units can end with zero bytes, which must survive.
func TestNALKeepsTrailingZeros(t *testing.T) {
	au := []byte{0, 0, 0, 1, 0x65, 1, 0, 0, 0, 0, 1, 0x65, 2, 0}
	payloads, err := packetize(H264, au, au, 100)
	if err != nil {
		t.Fatal(err)
	}
	got, err := depacketize(H264, payloads)
	if err != nil || !bytes.Equal(got, au) {
		t.Fatalf("got %x, %v", got, err)
	}
}

func TestDependencyDescriptor(t *testing.T) {
	// Values checked by hand against the syntax tables of the AV1 RTP specification.
	if got := dependencyDescriptor(0x1234, false, true, false); !bytes.Equal(got, []byte{0x81, 0x12, 0x34}) {
		t.Fatalf("delta: got %x", got)
	}
	want := []byte{0xC0, 0x00, 0x07, 0x80, 0x00, 0x3B, 0x41, 0x01, 0x00}
	if got := dependencyDescriptor(7, true, true, true); !bytes.Equal(got, want) {
		t.Fatalf("key: got %x", got)
	}
}

func TestDepacketizeRejectsBrokenFrames(t *testing.T) {
	for name, tc := range map[string]struct {
		codec    Codec
		payloads [][]byte
	}{
		"fragment without start":   {H264, [][]byte{{0x7C, 0x05, 1}}},
		"fragment without end":     {H264, [][]byte{{0x7C, 0x85, 1}}},
		"aggregate past the end":   {H264, [][]byte{{0x78, 0, 9, 0x65, 1}}},
		"H.265 fragment no start":  {H265, [][]byte{{0x62, 1, 0x13, 1}}},
		"AV1 continues nothing":    {AV1, [][]byte{{0x90, 0x30, 1}}},
		"AV1 never ends":           {AV1, [][]byte{{0x50, 0x30, 1}}},
		"AV1 element past the end": {AV1, [][]byte{{0x00, 0x7F, 0x30}}},
		"VP8 only a descriptor":    {VP8, [][]byte{{0x90, 0x80}}},
		"VP9 only a descriptor":    {VP9, [][]byte{{0x88}}},
	} {
		if got, err := depacketize(tc.codec, tc.payloads); err == nil {
			t.Errorf("%s: got %x", name, got)
		}
	}
}

func FuzzDepacketize(f *testing.F) {
	for _, codec := range videoCodecs {
		payloads, err := packetize(codec, clip(f, codec)[0], clip(f, codec)[0], 200)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(uint8(codec), payloads[0], payloads[len(payloads)-1])
	}
	f.Fuzz(func(t *testing.T, codec uint8, a, b []byte) {
		_, _ = depacketize(Codec(codec), [][]byte{a, b})
		_ = isKeyframe(Codec(codec), a)
		_ = startsKeyframe(Codec(codec), &rtpPacket{payload: a, extensions: []extension{{extDependency, b}}})
		_, _ = packetize(Codec(codec), a, b, 60)
	})
}
