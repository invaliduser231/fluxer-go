package dave

import (
	"bytes"
	"encoding/binary"
)

const (
	maxRanges     = maxRangeBytes / 2
	maxAudioFrame = 1275
	maxVideoFrame = 4 << 20
)

// split is a frame in the form in which it is sent, with the ranges that stay
// unencrypted.
type split struct {
	frame  []byte
	ranges []span
}

func (s *split) clear(b []byte) {
	if n := len(s.ranges); n > 0 && s.ranges[n-1].offset+s.ranges[n-1].size == len(s.frame) {
		s.ranges[n-1].size += len(b)
	} else {
		s.ranges = append(s.ranges, span{len(s.frame), len(b)})
	}
	s.frame = append(s.frame, b...)
}

func (s *split) secret(b []byte) { s.frame = append(s.frame, b...) }

// splitFrame applies the rules of the codec. A frame that does not follow the format of
// its codec is encrypted as a whole.
func splitFrame(codec Codec, frame []byte) split {
	s := split{frame: make([]byte, 0, len(frame)+trailerSize+maxTrailerData)}
	ok := true
	switch codec {
	case CodecVP8:
		ok = splitVP8(&s, frame)
	case CodecH264:
		ok = splitNALUnits(&s, frame, h264Header)
	case CodecH265:
		ok = splitNALUnits(&s, frame, h265Header)
	case CodecAV1:
		ok = splitAV1(&s, frame)
	default:
		s.secret(frame)
	}
	if !ok || len(s.ranges) > maxRanges {
		s.frame, s.ranges = append(s.frame[:0], frame...), nil
	}
	return s
}

func splitVP8(s *split, frame []byte) bool {
	header := 1
	if frame[0]&1 == 0 {
		header = 10
	}
	if len(frame) < header {
		return false
	}
	s.clear(frame[:header])
	s.secret(frame[header:])
	return true
}

var longStartCode = []byte{0, 0, 0, 1}

// nextNAL returns the start of the next NAL unit after a start code and the start of
// that start code. A start code in the last three bytes does not count.
func nextNAL(b []byte, from int) (unit, code int, ok bool) {
	for i := from; i < len(b)-3; {
		switch {
		case b[i+2] > 1:
			i += 3
		case b[i+2] == 0:
			i++
		case b[i] == 0 && b[i+1] == 0:
			if i > 0 && b[i-1] == 0 {
				return i + 3, i - 1, true
			}
			return i + 3, i, true
		default:
			i += 3
		}
	}
	return 0, 0, false
}

// splitNALUnits writes every NAL unit with a long start code. header returns how many
// bytes of a unit stay unencrypted, or 0 when it is malformed.
func splitNALUnits(s *split, frame []byte, header func(unit []byte) int) bool {
	start, _, ok := nextNAL(frame, 0)
	if !ok {
		return false
	}
	for ok {
		var next, end int
		if next, end, ok = nextNAL(frame, start); !ok {
			end = len(frame)
		}
		if end < start {
			return false
		}
		unit := frame[start:end]
		n := header(unit)
		if n == 0 || n > len(unit) {
			return false
		}
		s.clear(longStartCode)
		s.clear(unit[:n])
		s.secret(unit[n:])
		start = next
	}
	return true
}

func h264Header(unit []byte) int {
	if len(unit) == 0 {
		return 0
	}
	if kind := unit[0] & 0x1f; kind != 1 && kind != 5 {
		return len(unit)
	}
	return 1 + sliceHeaderBytes(unit[1:])
}

func h265Header(unit []byte) int {
	switch {
	case len(unit) < 2:
		return 0
	case unit[0]>>1&0x3f < 32:
		return 2
	}
	return len(unit)
}

// sliceHeaderBytes returns how many bytes of an H.264 slice cover its first three
// Exp-Golomb values. The last one is the ID of the picture parameter set, which
// packetizers read.
func sliceHeaderBytes(b []byte) int {
	bit, zeros := 0, 0
	for values := 0; values < 3 && bit < 8*len(b); {
		i := bit / 8
		if bit%8 == 0 && i >= 2 && b[i] == 3 && b[i-1] == 0 && b[i-2] == 0 {
			bit += 8
			continue
		}
		if b[i]>>(7-bit%8)&1 == 0 {
			bit++
			if zeros++; zeros >= 32 {
				return len(b) + 1
			}
			continue
		}
		bit += 1 + zeros
		zeros = 0
		values++
	}
	return bit/8 + 1
}

// startsUnit reports whether an encrypted part of an H.264 or H.265 frame contains a
// start code, which would break packetization.
func startsUnit(frame []byte, ranges []span) bool {
	at := 0
	contains := func(from, to int) bool {
		_, _, ok := nextNAL(frame[max(from-2, 0):min(to, len(frame))], 0)
		return ok
	}
	for _, r := range ranges {
		if at != r.offset && contains(at, r.offset+2) {
			return true
		}
		at = r.offset + r.size
	}
	return at != len(frame) && contains(at, len(frame))
}

const (
	obuHasExtension = 1 << 2
	obuHasSize      = 1 << 1

	obuTemporalDelimiter = 2
	obuTileList          = 8
	obuPadding           = 15
)

type obu struct {
	header  []byte
	size    []byte
	payload []byte
	rest    []byte
}

func readOBU(b []byte) (obu, bool) {
	header := 1
	if b[0]&obuHasExtension != 0 {
		header = 2
	}
	if len(b) <= header {
		return obu{}, false
	}
	o := obu{header: b[:header], payload: b[header:]}
	if b[0]&obuHasSize != 0 {
		size, n := binary.Uvarint(b[header:])
		if n <= 0 || size > uint64(len(b)-header-n) {
			return obu{}, false
		}
		o.size = b[header : header+n]
		o.payload = b[header+n : header+n+int(size)]
		o.rest = b[header+n+int(size):]
	}
	return o, true
}

// splitAV1 drops the OBUs that RTP does not carry and the size of the last OBU.
func splitAV1(s *split, frame []byte) bool {
	for len(frame) > 0 {
		o, ok := readOBU(frame)
		if !ok {
			return false
		}
		frame = o.rest
		switch o.header[0] >> 3 & 0xf {
		case obuTemporalDelimiter, obuTileList, obuPadding:
			continue
		}
		header := bytes.Clone(o.header)
		if len(frame) == 0 {
			header[0] &^= obuHasSize
		}
		s.clear(header)
		if o.size != nil && len(frame) > 0 {
			s.clear(binary.AppendUvarint(nil, uint64(len(o.payload))))
		}
		s.secret(o.payload)
	}
	return true
}

// lastOBU returns the position of the last OBU and whether it has a size.
func lastOBU(frame []byte) (at int, o obu, ok bool) {
	for {
		if at == len(frame) {
			return 0, obu{}, false
		}
		if o, ok = readOBU(frame[at:]); !ok || len(o.rest) == 0 {
			return at, o, ok
		}
		at = len(frame) - len(o.rest)
	}
}

// withoutLastSize undoes the size that a depacketizer adds to the last OBU.
func withoutLastSize(frame []byte) ([]byte, bool) {
	at, o, ok := lastOBU(frame)
	if !ok || o.size == nil {
		return frame, false
	}
	out := make([]byte, 0, len(frame))
	out = append(append(append(out, frame[:at]...), o.header...), o.payload...)
	out[at] &^= obuHasSize
	return out, true
}

func withLastSize(frame []byte) []byte {
	at, o, ok := lastOBU(frame)
	if !ok || o.size != nil {
		return frame
	}
	out := make([]byte, 0, len(frame)+binary.MaxVarintLen32)
	out = append(append(out, frame[:at]...), o.header...)
	out[at] |= obuHasSize
	out = binary.AppendUvarint(out, uint64(len(o.payload)))
	return append(out, o.payload...)
}
