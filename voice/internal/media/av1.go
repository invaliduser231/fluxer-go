package media

import (
	"iter"
	"math/bits"
)

const (
	obuSequenceHeader = 1
	obuFrameHeader    = 3
	obuFrame          = 6

	obuHasSize = 1 << 1

	av1Continues = 1 << 7
	av1Continued = 1 << 6
	av1OneOBU    = 1 << 4
	av1NewCoded  = 1 << 3
)

type obu struct {
	header  []byte
	payload []byte
}

func (o obu) kind() byte { return o.header[0] >> 3 & 15 }

// carried reports whether RTP transports the unit. Temporal delimiters, tile lists and padding
// are left out.
func (o obu) carried() bool { k := o.kind(); return k == 1 || k >= 3 && k <= 7 }

func readLEB128(b []byte) (value, n int, ok bool) {
	for i := range min(len(b), 5) {
		value |= int(b[i]&0x7F) << (7 * i)
		if b[i]&0x80 == 0 {
			return value, i + 1, true
		}
	}
	return 0, 0, false
}

func appendLEB128(b []byte, v int) []byte {
	for ; v >= 0x80; v >>= 7 {
		b = append(b, byte(v)|0x80)
	}
	return append(b, byte(v))
}

// readOBU splits the first unit off b. A unit without a size takes the rest.
func readOBU(b []byte) (o obu, rest []byte, ok bool) {
	n := 1
	if len(b) == 0 || b[0]&0x81 != 0 {
		return o, nil, false
	}
	if b[0]&4 != 0 {
		n = 2
	}
	if len(b) < n {
		return o, nil, false
	}
	o.header, b = b[:n], b[n:]
	if o.header[0]&obuHasSize == 0 {
		o.payload = b
		return o, nil, true
	}
	size, n, ok := readLEB128(b)
	if !ok || n+size > len(b) {
		return o, nil, false
	}
	o.payload = b[n : n+size]
	return o, b[n+size:], true
}

func obus(b []byte) iter.Seq2[obu, bool] {
	return func(yield func(obu, bool) bool) {
		for len(b) > 0 {
			o, rest, ok := readOBU(b)
			if !yield(o, ok) || !ok {
				return
			}
			b = rest
		}
	}
}

func appendOBU(b []byte, o obu, sized bool) []byte {
	first := o.header[0] &^ obuHasSize
	if sized {
		first |= obuHasSize
	}
	b = append(append(b, first), o.header[1:]...)
	if sized {
		b = appendLEB128(b, len(o.payload))
	}
	return append(b, o.payload...)
}

// splitAV1 packetizes a temporal unit with one unit or a part of one in each packet.
func splitAV1(tu []byte, size int) ([][]byte, error) {
	var out [][]byte
	for o, ok := range obus(tu) {
		if !ok {
			return nil, errAccessUnit
		}
		if !o.carried() {
			continue
		}
		flags := byte(av1OneOBU)
		if len(out) == 0 && o.kind() == obuSequenceHeader {
			flags |= av1NewCoded
		}
		chunks(appendOBU(nil, o, false), size-1, func(chunk []byte, first, last bool) {
			header := flags
			if !first {
				header = av1OneOBU | av1Continues
			}
			if !last {
				header |= av1Continued
			}
			out = append(out, concat([]byte{header}, chunk))
		})
	}
	if len(out) == 0 {
		return nil, errAccessUnit
	}
	return out, nil
}

// joinAV1 returns the temporal unit in the form end-to-end encryption authenticates: every unit
// has a size except the last one.
func joinAV1(payloads [][]byte) ([]byte, error) {
	var elements [][]byte
	open := false
	for _, p := range payloads {
		if len(p) < 2 {
			return nil, errPayload
		}
		header, rest := p[0], p[1:]
		if header&av1Continues != 0 != open {
			return nil, errPayload
		}
		count := int(header >> 4 & 3)
		for i := 1; len(rest) > 0; i++ {
			n := len(rest)
			if i != count {
				size, skip, ok := readLEB128(rest)
				if !ok || skip+size > len(rest) {
					return nil, errPayload
				}
				rest, n = rest[skip:], size
			}
			if open {
				elements[len(elements)-1] = append(elements[len(elements)-1], rest[:n]...)
				open = false
			} else {
				elements = append(elements, append([]byte(nil), rest[:n]...))
			}
			rest = rest[n:]
		}
		open = header&av1Continued != 0
	}
	if open {
		return nil, errPayload
	}
	var units []obu
	total := 0
	for _, e := range elements {
		o, rest, ok := readOBU(e)
		if !ok || len(rest) > 0 {
			return nil, errPayload
		}
		if o.carried() {
			units = append(units, o)
			total += len(e) + 5
		}
	}
	if len(units) == 0 {
		return nil, errPayload
	}
	out := make([]byte, 0, total)
	for i, o := range units {
		out = appendOBU(out, o, i < len(units)-1)
	}
	return out, nil
}

// sizeAV1 adds the size that joinAV1 left out.
func sizeAV1(tu []byte) []byte {
	var out []byte
	for o, ok := range obus(tu) {
		if !ok {
			return tu
		}
		out = appendOBU(out, o, true)
	}
	return out
}

func av1Keyframe(tu []byte) bool {
	for o, ok := range obus(tu) {
		if !ok {
			return false
		}
		if k := o.kind(); (k == obuFrame || k == obuFrameHeader) && len(o.payload) > 0 {
			return o.payload[0]&0xE0 == 0
		}
	}
	return false
}

const (
	ddTemplateKey   = 0
	ddTemplateDelta = 1
)

// dependencyDescriptor returns the AV1 dependency descriptor of a packet in a stream without
// layers, where every frame needs the one before it. Keyframes also have the template structure.
func dependencyDescriptor(frame uint16, keyframe, first, last bool) []byte {
	var w bitWriter
	w.flag(first)
	w.flag(last)
	if !keyframe {
		w.bits(6, ddTemplateDelta)
		w.bits(16, uint32(frame))
		return w.b
	}
	w.bits(6, ddTemplateKey)
	w.bits(16, uint32(frame))
	w.bits(5, 0b10000) // only the structure follows
	w.bits(6, 0)       // template ID offset
	w.bits(5, 0)       // one decode target
	w.bits(2, 0)       // the second template is in the same layer
	w.bits(2, 3)       // no more templates
	w.bits(2, 2)       // key template: switch
	w.bits(2, 3)       // delta template: required
	w.bits(1, 0)       // the key template has no references
	w.bits(1, 1)       // the delta template refers to
	w.bits(4, 0)       // the previous frame
	w.bits(1, 0)       // and nothing else
	w.bits(1, 1)       // one chain
	w.bits(4, 0)       // distance in the chain, key template
	w.bits(4, 1)       // distance in the chain, delta template
	w.bits(1, 0)       // no resolutions
	return w.b
}

type bitWriter struct {
	b   []byte
	pos int
}

func (w *bitWriter) flag(v bool) {
	if v {
		w.bits(1, 1)
	} else {
		w.bits(1, 0)
	}
}

func (w *bitWriter) bits(n int, v uint32) {
	for i := n - 1; i >= 0; i-- {
		if w.pos%8 == 0 {
			w.b = append(w.b, 0)
		}
		w.b[w.pos/8] |= bits.Reverse8(1<<(w.pos%8)) & -byte(v>>i&1)
		w.pos++
	}
}
