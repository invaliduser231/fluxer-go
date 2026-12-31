package media

import (
	"bytes"
	"errors"
)

const (
	frameLenMax     = 4<<20 + 83
	framePacketsMax = 4121
)

var (
	errAccessUnit = errors.New("media: malformed access unit")
	errPayload    = errors.New("media: malformed video payload")
)

// packetize splits an access unit into RTP payloads of at most size bytes. plain is the access
// unit before encryption and sealed the one to send.
func packetize(codec Codec, plain, sealed []byte, size int) ([][]byte, error) {
	if len(plain) == 0 || len(sealed) == 0 || len(sealed) > frameLenMax {
		return nil, errAccessUnit
	}
	var out [][]byte
	var err error
	switch codec {
	case VP8:
		out = splitVP8(sealed, size)
	case VP9:
		out, err = splitVP9(plain, sealed, size)
	case H264:
		out, err = splitNALs(sealed, size, h264Format{})
	case H265:
		out, err = splitNALs(sealed, size, h265Format{})
	case AV1:
		out, err = splitAV1(sealed, size)
	default:
		return nil, errAccessUnit
	}
	if err == nil && len(out) > framePacketsMax {
		err = errAccessUnit
	}
	return out, err
}

// depacketize joins the RTP payloads of one frame.
func depacketize(codec Codec, payloads [][]byte) ([]byte, error) {
	switch codec {
	case VP8:
		return joinVPX(payloads, vp8HeaderLen)
	case VP9:
		return joinVPX(payloads, vp9HeaderLen)
	case H264:
		return joinNALs(payloads, h264Format{})
	case H265:
		return joinNALs(payloads, h265Format{})
	case AV1:
		return joinAV1(payloads)
	}
	return nil, errPayload
}

// isKeyframe reports whether an unencrypted access unit is a keyframe.
func isKeyframe(codec Codec, au []byte) bool {
	switch codec {
	case VP8:
		return len(au) > 0 && au[0]&1 == 0
	case VP9:
		_, existing, inter, _, ok := vp9Header(au)
		return ok && !existing && !inter
	case H264:
		return hasNAL(au, func(nal []byte) bool { return nal[0]&0x1F == 5 })
	case H265:
		return hasNAL(au, func(nal []byte) bool { t := nal[0] >> 1 & 0x3F; return t >= 16 && t <= 21 })
	case AV1:
		return av1Keyframe(au)
	}
	return false
}

func hasNAL(au []byte, match func([]byte) bool) bool {
	for nal := range annexB(au) {
		if len(nal) > 0 && match(nal) {
			return true
		}
	}
	return false
}

// startsKeyframe reports whether an RTP payload belongs to a keyframe, as far as the parts that
// are never encrypted show it.
func startsKeyframe(codec Codec, p *rtpPacket) bool {
	b := p.payload
	switch codec {
	case VP8:
		n, ok := vp8HeaderLen(b)
		return ok && b[0]&0x17 == 0x10 && b[n]&1 == 0
	case VP9:
		return len(b) > 0 && b[0]&0x48 == 0x08
	case H264, H265:
		var f nalFormat = h264Format{}
		if codec == H265 {
			f = h265Format{}
		}
		data, err := joinNALs([][]byte{b}, f)
		if err != nil {
			data = fragmentHeader(b, f)
		}
		return isKeyframe(codec, data)
	case AV1:
		dd := p.extension(extDependency)
		return len(dd) > 0 && dd[0]&0x3F == ddTemplateKey
	}
	return false
}

func chunks(b []byte, size int, emit func(chunk []byte, first, last bool)) {
	first := true
	for len(b) > 0 {
		n := min(size, len(b))
		emit(b[:n], first, n == len(b))
		b, first = b[n:], false
	}
}

func concat(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
