package media

import "bytes"

func splitVP8(frame []byte, size int) [][]byte {
	var out [][]byte
	chunks(frame, size-1, func(chunk []byte, first, _ bool) {
		header := byte(0)
		if first {
			header = 0x10
		}
		out = append(out, concat([]byte{header}, chunk))
	})
	return out
}

func splitVP9(plain, frame []byte, size int) ([][]byte, error) {
	predicted, ok := vp9Predicted(plain)
	if !ok {
		return nil, errAccessUnit
	}
	var out [][]byte
	chunks(frame, size-1, func(chunk []byte, first, last bool) {
		header := byte(0)
		if predicted {
			header |= 0x40
		}
		if first {
			header |= 0x08
		}
		if last {
			header |= 0x04
		}
		out = append(out, concat([]byte{header}, chunk))
	})
	return out, nil
}

func joinVPX(payloads [][]byte, headerLen func([]byte) (int, bool)) ([]byte, error) {
	var out bytes.Buffer
	for _, p := range payloads {
		n, ok := headerLen(p)
		if !ok {
			return nil, errPayload
		}
		out.Write(p[n:])
	}
	return out.Bytes(), nil
}

// vp8HeaderLen returns the length of the payload descriptor of RFC 7741.
func vp8HeaderLen(b []byte) (int, bool) {
	if len(b) < 2 {
		return 0, false
	}
	n := 1
	if b[0]&0x80 != 0 {
		ext := b[1]
		n++
		if ext&0x80 != 0 {
			if n < len(b) && b[n]&0x80 != 0 {
				n++
			}
			n++
		}
		if ext&0x40 != 0 {
			n++
		}
		if ext&0x30 != 0 {
			n++
		}
	}
	return n, n < len(b)
}

// vp9HeaderLen returns the length of the payload descriptor of RFC 9628.
func vp9HeaderLen(b []byte) (int, bool) {
	r := byteReader{b: b}
	header := r.next()
	flexible, predicted := header&0x10 != 0, header&0x40 != 0
	if header&0x80 != 0 && r.next()&0x80 != 0 {
		r.next()
	}
	if header&0x20 != 0 {
		r.next()
		if !flexible {
			r.next()
		}
	}
	if flexible && predicted {
		for range 3 {
			if r.next()&1 == 0 {
				break
			}
		}
	}
	if header&0x02 != 0 {
		structure := r.next()
		if structure&0x10 != 0 {
			r.pos += (int(structure>>5) + 1) * 4
		}
		if structure&0x08 != 0 {
			for range r.next() {
				r.pos += int(r.next() >> 2 & 3)
			}
		}
	}
	return r.pos, r.pos < len(b)
}

type byteReader struct {
	b   []byte
	pos int
}

func (r *byteReader) next() byte {
	r.pos++
	if r.pos > len(r.b) {
		return 0
	}
	return r.b[r.pos-1]
}

// vp9Header reads the start of an uncompressed VP9 header.
func vp9Header(frame []byte) (r bitReader, existing, inter, shown, ok bool) {
	r = bitReader{b: frame}
	if r.bits(2) != 2 {
		return r, false, false, false, false
	}
	profile := r.bits(1) | r.bits(1)<<1
	if profile == 3 && r.bits(1) != 0 {
		return r, false, false, false, false
	}
	if r.bits(1) == 1 {
		return r, true, false, false, !r.short
	}
	inter = r.bits(1) == 1
	shown = r.bits(1) == 1
	r.bits(1)
	return r, false, inter, shown, !r.short
}

// vp9Predicted reports whether the frame needs an earlier one.
func vp9Predicted(frame []byte) (predicted, ok bool) {
	r, existing, inter, shown, ok := vp9Header(frame)
	if !ok || existing {
		return existing, ok
	}
	if inter && !shown {
		return r.bits(1) == 0, !r.short
	}
	return inter, true
}

type bitReader struct {
	b     []byte
	pos   int
	short bool
}

func (r *bitReader) bits(n int) uint32 {
	var v uint32
	for range n {
		if r.pos/8 >= len(r.b) {
			r.short = true
			return 0
		}
		v = v<<1 | uint32(r.b[r.pos/8]>>(7-r.pos%8)&1)
		r.pos++
	}
	return v
}
