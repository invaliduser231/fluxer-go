package voice

import (
	"bytes"
	"testing"
)

func TestPlainAnnexB(t *testing.T) {
	in := []byte{0, 0, 0, 1, 9, 0x10, 0, 0, 1, 0x67, 5, 0, 0, 0, 1, 0x68, 6, 0, 0, 1, 0x65, 7, 0}
	want := []byte{0, 0, 0, 1, 0x67, 5, 0, 0, 0, 1, 0x68, 6, 0, 0, 0, 1, 0x65, 7, 0}
	if got := plainAnnexB(H264, in); !bytes.Equal(got, want) {
		t.Errorf("got %x", got)
	}
	if got := plainAnnexB(VP8, in); !bytes.Equal(got, in) {
		t.Errorf("VP8 changed to %x", got)
	}
}

func TestIsKeyframe(t *testing.T) {
	tests := []struct {
		codec Codec
		data  []byte
		want  bool
	}{
		{VP8, []byte{0x10}, true},
		{VP8, []byte{0x11}, false},
		{VP9, []byte{0x82}, true},
		{VP9, []byte{0x86}, false},
		{H264, []byte{0, 0, 0, 1, 0x67, 1, 0, 0, 1, 0x65, 1}, true},
		{H264, []byte{0, 0, 0, 1, 0x41, 1}, false},
		{H265, []byte{0, 0, 0, 1, 0x40, 1, 0, 0, 1, 0x26, 1}, true},
		{H265, []byte{0, 0, 0, 1, 0x02, 1}, false},
		{AV1, []byte{0x12, 0, 0x0a, 1, 0}, true},
		{AV1, []byte{0x12, 0, 0x32, 1, 0}, false},
		{AV1, []byte{0x12, 0xff}, false},
		{VP8, nil, false},
	}
	for _, tt := range tests {
		if got := isKeyframe(tt.codec, tt.data); got != tt.want {
			t.Errorf("%s %x: got %v", tt.codec, tt.data, got)
		}
	}
}
