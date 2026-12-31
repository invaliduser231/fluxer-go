// Package media is the media plane of the Fluxer voice server: the QUIC transport
// and the RTP streams on it.
package media

import "time"

// Codec identifies the encoding of a media frame.
type Codec uint8

// Codecs of the Fluxer voice server. Opus is the only audio codec.
const (
	Opus Codec = iota + 1
	AV1
	H264
	H265
	VP8
	VP9
)

var codecNames = [...]string{Opus: "opus", AV1: "AV1", H264: "H264", H265: "H265", VP8: "VP8", VP9: "VP9"}

// String returns the name the signalling protocol uses for the codec.
func (c Codec) String() string {
	if c == 0 || int(c) >= len(codecNames) {
		return "unknown"
	}
	return codecNames[c]
}

// ParseCodec returns the codec with the given signalling name.
func ParseCodec(name string) (Codec, bool) {
	for c, n := range codecNames {
		if n == name && n != "" {
			return Codec(c), true
		}
	}
	return 0, false
}

// Video reports whether the codec is a video codec.
func (c Codec) Video() bool { return c > Opus && int(c) < len(codecNames) }

// CodecParameters binds a codec to the payload types offered in signalling.
type CodecParameters struct {
	Codec          Codec
	PayloadType    uint8
	RTXPayloadType uint8
}

// Frame is a complete, decrypted media frame.
type Frame struct {
	Codec Codec
	Data  []byte
	// Timestamp is the RTP timestamp, at 48 kHz for audio and 90 kHz for video.
	Timestamp uint32
	// CaptureTime is the capture time on the clock of the sender, which all streams of
	// one sender share. That clock need not show the real time. The time is zero until a
	// sender report arrived.
	CaptureTime time.Time
	// Received is the local arrival time of the packet that completed the frame.
	Received time.Time
	Keyframe bool
	// Lost counts the audio frames missing before this one. For video it only tells that
	// some are missing.
	Lost int
	// Level is the audio level in dB below full scale, 0 to 127. HasLevel reports
	// whether the packet had one.
	Level    uint8
	HasLevel bool
}

// Sealer encrypts outgoing frames. An error drops the frame.
type Sealer interface {
	Seal(codec Codec, frame []byte) ([]byte, error)
}

// Opener decrypts incoming frames. An error drops the frame.
type Opener interface {
	Open(ssrc uint32, codec Codec, frame []byte) ([]byte, error)
}
