package voice

import "bytes"

func isKeyframe(c Codec, b []byte) bool {
	if len(b) == 0 {
		return false
	}
	switch c {
	case VP8:
		return b[0]&1 == 0
	case VP9:
		return vp9Keyframe(b[0])
	case H264:
		return hasUnit(b, func(h byte) bool { return h&0x1f == 5 })
	case H265:
		return hasUnit(b, func(h byte) bool { t := h >> 1 & 0x3f; return t >= 16 && t <= 21 })
	case AV1:
		return av1Keyframe(b)
	}
	return false
}

func vp9Keyframe(h byte) bool {
	if h>>6 != 2 {
		return false
	}
	if h>>4&3 == 3 {
		return h>>1&3 == 0
	}
	return h>>2&3 == 0
}

func hasUnit(b []byte, match func(header byte) bool) bool {
	for {
		i := bytes.Index(b, []byte{0, 0, 1})
		if i < 0 || i+3 >= len(b) {
			return false
		}
		if match(b[i+3]) {
			return true
		}
		b = b[i+3:]
	}
}

// plainAnnexB rewrites a picture the way an RTP receiver puts it back together: 4-byte start codes,
// no access unit delimiters and no filler. Encryption covers these bytes, so both sides need the
// same ones.
func plainAnnexB(c Codec, b []byte) []byte {
	if c != H264 && c != H265 {
		return b
	}
	skip := func(h byte) bool { t := h & 0x1f; return t == 9 || t == 12 }
	if c == H265 {
		skip = func(h byte) bool { t := h >> 1 & 0x3f; return t == 35 || t == 38 }
	}
	out := make([]byte, 0, len(b)+8)
	_, rest, _ := bytes.Cut(b, []byte{0, 0, 1})
	for len(rest) > 0 {
		unit, next, _ := bytes.Cut(rest, []byte{0, 0, 1})
		if len(next) > 0 {
			unit = bytes.TrimRight(unit, "\x00")
		}
		if len(unit) > 0 && !skip(unit[0]) {
			out = append(append(out, 0, 0, 0, 1), unit...)
		}
		rest = next
	}
	return out
}

// av1Keyframe looks for a sequence header, which every AV1 key picture brings along.
func av1Keyframe(b []byte) bool {
	for len(b) > 0 {
		kind, i := b[0]>>3&15, 1
		if kind == 1 {
			return true
		}
		if b[0]&4 != 0 {
			i++
		}
		if b[0]&2 == 0 {
			return false
		}
		size := 0
		for shift := 0; ; shift += 7 {
			if i >= len(b) || shift > 28 {
				return false
			}
			size |= int(b[i]&0x7f) << shift
			i++
			if b[i-1]&0x80 == 0 {
				break
			}
		}
		if size > len(b)-i {
			return false
		}
		b = b[i+size:]
	}
	return false
}
