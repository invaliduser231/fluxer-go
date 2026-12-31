package mls

import "encoding/binary"

const maxVector = 1<<30 - 1

// reader decodes the presentation language of RFC 9420. After a failure every read
// returns a zero value and bad stays set. Returned slices alias the input.
type reader struct {
	b   []byte
	bad bool
}

func (r *reader) take(n int) []byte {
	if r.bad || n < 0 || n > len(r.b) {
		r.bad = true
		return nil
	}
	out := r.b[:n:n]
	r.b = r.b[n:]
	return out
}

func (r *reader) u8() uint8 {
	if b := r.take(1); b != nil {
		return b[0]
	}
	return 0
}

func (r *reader) u16() uint16 {
	if b := r.take(2); b != nil {
		return binary.BigEndian.Uint16(b)
	}
	return 0
}

func (r *reader) u32() uint32 {
	if b := r.take(4); b != nil {
		return binary.BigEndian.Uint32(b)
	}
	return 0
}

func (r *reader) u64() uint64 {
	if b := r.take(8); b != nil {
		return binary.BigEndian.Uint64(b)
	}
	return 0
}

func (r *reader) flag() bool {
	v := r.u8()
	if v > 1 {
		r.bad = true
	}
	return v == 1
}

func (r *reader) length() int {
	first := r.u8()
	size := 1 << (first >> 6)
	n := int(first & 0x3f)
	if size > 4 {
		r.bad = true
		return 0
	}
	for _, b := range r.take(size - 1) {
		n = n<<8 | int(b)
	}
	if n < minLength(size) {
		r.bad = true
	}
	return n
}

func minLength(size int) int {
	switch size {
	case 2:
		return 1 << 6
	case 4:
		return 1 << 14
	}
	return 0
}

func (r *reader) vec() []byte { return r.take(r.length()) }

func (r *reader) each(item func(*reader)) {
	sub := reader{b: r.vec()}
	for len(sub.b) > 0 && !sub.bad {
		item(&sub)
	}
	r.bad = r.bad || sub.bad
}

func (r *reader) u16s() []uint16 {
	var out []uint16
	r.each(func(r *reader) { out = append(out, r.u16()) })
	return out
}

// since returns the bytes read after start, an earlier value of r.b.
func (r *reader) since(start []byte) []byte {
	n := len(start) - len(r.b)
	return start[:n:n]
}

func (r *reader) end() error {
	if r.bad || len(r.b) > 0 {
		return ErrMalformed
	}
	return nil
}

type writer struct{ b []byte }

func (w *writer) u8(v uint8)   { w.b = append(w.b, v) }
func (w *writer) u16(v uint16) { w.b = binary.BigEndian.AppendUint16(w.b, v) }
func (w *writer) u32(v uint32) { w.b = binary.BigEndian.AppendUint32(w.b, v) }
func (w *writer) u64(v uint64) { w.b = binary.BigEndian.AppendUint64(w.b, v) }
func (w *writer) raw(b []byte) { w.b = append(w.b, b...) }

func (w *writer) flag(v bool) {
	if v {
		w.u8(1)
	} else {
		w.u8(0)
	}
}

func (w *writer) vec(b []byte) {
	switch n := len(b); {
	case n < 1<<6:
		w.u8(uint8(n))
	case n < 1<<14:
		w.u16(1<<14 | uint16(n))
	case n <= maxVector:
		w.u32(2<<30 | uint32(n))
	default:
		panic("mls: vector too long")
	}
	w.raw(b)
}

func (w *writer) nested(f func(*writer)) {
	var sub writer
	f(&sub)
	w.vec(sub.b)
}

func (w *writer) u16s(v ...uint16) {
	w.nested(func(w *writer) {
		for _, x := range v {
			w.u16(x)
		}
	})
}
