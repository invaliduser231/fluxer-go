package media

import (
	"bytes"
	"encoding/binary"
	"iter"
)

var startCode = []byte{0, 0, 0, 1}

// nalFormat has what differs between RFC 6184 and RFC 7798.
type nalFormat interface {
	headerLen() int
	// kind returns the unit type, or false for a header that is not valid in a payload.
	kind(header []byte) (uint8, bool)
	// aggregate returns the header of a packet with several units.
	aggregate(nals [][]byte) []byte
	// fragment returns the payload prefix of a part of a unit.
	fragment(nal []byte, start, end bool) []byte
	// restore returns the unit header a fragment belongs to and the length of its prefix.
	restore(b []byte) (header []byte, prefix int)
	kinds() (aggregate, fragment uint8)
}

type h264Format struct{}

func (h264Format) headerLen() int { return 1 }

func (h264Format) kind(b []byte) (uint8, bool) { return b[0] & 0x1F, b[0]&0x80 == 0 && b[0]&0x1F != 0 }

func (h264Format) kinds() (uint8, uint8) { return 24, 28 }

func (h264Format) aggregate(nals [][]byte) []byte {
	var ref byte
	for _, nal := range nals {
		ref = max(ref, nal[0]&0x60)
	}
	return []byte{ref | 24}
}

func (h264Format) fragment(nal []byte, start, end bool) []byte {
	return []byte{nal[0]&0x60 | 28, fragmentFlags(start, end) | nal[0]&0x1F}
}

func (h264Format) restore(b []byte) ([]byte, int) { return []byte{b[0]&0x60 | b[1]&0x1F}, 2 }

type h265Format struct{}

func (h265Format) headerLen() int { return 2 }

func (h265Format) kind(b []byte) (uint8, bool) {
	return b[0] >> 1 & 0x3F, b[0]&0x80 == 0 && b[1]&7 != 0
}

func (h265Format) kinds() (uint8, uint8) { return 48, 49 }

func (h265Format) aggregate(nals [][]byte) []byte {
	layer, temporal := uint16(0x3F), uint16(7)
	for _, nal := range nals {
		h := be16(nal)
		layer, temporal = min(layer, h>>3&0x3F), min(temporal, h&7)
	}
	return binary.BigEndian.AppendUint16(nil, 48<<9|layer<<3|temporal)
}

func (h265Format) fragment(nal []byte, start, end bool) []byte {
	return []byte{nal[0]&0x81 | 49<<1, nal[1], fragmentFlags(start, end) | nal[0]>>1&0x3F}
}

func (h265Format) restore(b []byte) ([]byte, int) {
	return []byte{b[0]&0x81 | b[2]&0x3F<<1, b[1]}, 3
}

func fragmentFlags(start, end bool) byte {
	var f byte
	if start {
		f |= 0x80
	}
	if end {
		f |= 0x40
	}
	return f
}

// annexB yields the units between the start codes. Zero bytes before a start code belong to the
// unit, because encrypted units can end with them.
func annexB(b []byte) iter.Seq[[]byte] {
	return func(yield func([]byte) bool) {
		start := bytes.Index(b, startCode[1:])
		if start < 0 {
			yield(b)
			return
		}
		b = b[start+3:]
		for {
			next := bytes.Index(b, startCode[1:])
			if next < 0 {
				yield(b)
				return
			}
			end := next
			if end > 0 && b[end-1] == 0 {
				end--
			}
			if !yield(b[:end]) {
				return
			}
			b = b[next+3:]
		}
	}
}

func splitNALs(au []byte, size int, f nalFormat) ([][]byte, error) {
	var out, pending [][]byte
	pendingLen := f.headerLen()
	flush := func() {
		switch len(pending) {
		case 0:
		case 1:
			out = append(out, bytes.Clone(pending[0]))
		default:
			packet := append(make([]byte, 0, pendingLen), f.aggregate(pending)...)
			for _, nal := range pending {
				packet = binary.BigEndian.AppendUint16(packet, uint16(len(nal)))
				packet = append(packet, nal...)
			}
			out = append(out, packet)
		}
		pending, pendingLen = nil, f.headerLen()
	}
	aggregate, _ := f.kinds()
	for nal := range annexB(au) {
		if len(nal) <= f.headerLen() {
			return nil, errAccessUnit
		}
		if kind, ok := f.kind(nal); !ok || kind >= aggregate {
			return nil, errAccessUnit
		}
		if len(nal) > size {
			flush()
			prefix := len(f.fragment(nal, false, false))
			chunks(nal[f.headerLen():], size-prefix, func(chunk []byte, first, last bool) {
				out = append(out, concat(f.fragment(nal, first, last), chunk))
			})
			continue
		}
		if pendingLen+2+len(nal) > size {
			flush()
		}
		pending = append(pending, nal)
		pendingLen += 2 + len(nal)
	}
	flush()
	return out, nil
}

func joinNALs(payloads [][]byte, f nalFormat) ([]byte, error) {
	var out bytes.Buffer
	open := false
	aggregate, fragment := f.kinds()
	for _, p := range payloads {
		if len(p) <= f.headerLen() {
			return nil, errPayload
		}
		kind, ok := f.kind(p)
		if !ok || open && kind != fragment {
			return nil, errPayload
		}
		switch {
		case kind < aggregate:
			out.Write(startCode)
			out.Write(p)
		case kind == aggregate:
			for rest := p[f.headerLen():]; len(rest) > 0; {
				if len(rest) < 2 {
					return nil, errPayload
				}
				n := int(be16(rest))
				if n <= f.headerLen() || 2+n > len(rest) {
					return nil, errPayload
				}
				out.Write(startCode)
				out.Write(rest[2 : 2+n])
				rest = rest[2+n:]
			}
		case kind == fragment:
			if len(p) <= f.headerLen()+1 {
				return nil, errPayload
			}
			header, prefix := f.restore(p)
			start, end := p[prefix-1]&0x80 != 0, p[prefix-1]&0x40 != 0
			if start == open || start && end {
				return nil, errPayload
			}
			if start {
				out.Write(startCode)
				out.Write(header)
			}
			out.Write(p[prefix:])
			open = !end
		default:
			return nil, errPayload
		}
	}
	if open || out.Len() == 0 {
		return nil, errPayload
	}
	return out.Bytes(), nil
}

// fragmentHeader returns the unit header of a single fragment, or nil for another payload.
func fragmentHeader(b []byte, f nalFormat) []byte {
	if len(b) <= f.headerLen()+1 {
		return nil
	}
	_, fragment := f.kinds()
	if kind, ok := f.kind(b); !ok || kind != fragment {
		return nil
	}
	header, _ := f.restore(b)
	return header
}
