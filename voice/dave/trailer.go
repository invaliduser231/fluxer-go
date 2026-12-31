package dave

import (
	"encoding/binary"
	"math"
)

const (
	tagSize     = 16
	nonceSize   = 12
	trailerSize = tagSize + 1 + 2
	// The nonce and the clear ranges share this many bytes of the trailer.
	maxTrailerData = 64
	maxNonceBytes  = 5
	maxRangeBytes  = maxTrailerData - maxNonceBytes
	marker         = 0xfa
)

// span is a range of a frame that stays unencrypted.
type span struct{ offset, size int }

type trailer struct {
	body   int
	nonce  uint32
	ranges []span
}

// readUvarint reads a minimally encoded LEB128 number. It returns 0 bytes when there is
// none.
func readUvarint(b []byte) (uint64, int) {
	v, n := binary.Uvarint(b)
	if n <= 0 || n > 1 && b[n-1] == 0 {
		return 0, 0
	}
	return v, n
}

func parseTrailer(frame []byte) (trailer, bool) {
	var t trailer
	n := len(frame)
	if n < trailerSize || frame[n-1] != marker || frame[n-2] != marker {
		return t, false
	}
	size := int(frame[n-3])
	t.body = n - size
	if size < trailerSize || size > trailerSize+maxTrailerData || t.body <= 0 {
		return t, false
	}
	data := frame[t.body+tagSize : n-3]
	nonce, read := readUvarint(data)
	if read == 0 || nonce > math.MaxUint32 {
		return t, false
	}
	t.nonce = uint32(nonce)
	end := -1
	for data = data[read:]; len(data) > 0; {
		offset, n := readUvarint(data)
		size, m := readUvarint(data[n:])
		if n == 0 || m == 0 || size == 0 || offset > uint64(t.body) || size > uint64(t.body)-offset || int(offset) <= end {
			return t, false
		}
		end = int(offset + size)
		t.ranges = append(t.ranges, span{int(offset), int(size)})
		data = data[n+m:]
	}
	return t, true
}

func appendRanges(b []byte, ranges []span) []byte {
	for _, r := range ranges {
		b = binary.AppendUvarint(b, uint64(r.offset))
		b = binary.AppendUvarint(b, uint64(r.size))
	}
	return b
}

// gather appends the clear bytes and then the other bytes of a frame to b.
func gather(b, frame []byte, ranges []span) []byte {
	for _, r := range ranges {
		b = append(b, frame[r.offset:r.offset+r.size]...)
	}
	at := 0
	for _, r := range ranges {
		b = append(b, frame[at:r.offset]...)
		at = r.offset + r.size
	}
	return append(b, frame[at:]...)
}

// scatter writes the bytes between the clear ranges of a frame.
func scatter(frame, secret []byte, ranges []span) {
	at := 0
	for _, r := range ranges {
		secret = secret[copy(frame[at:r.offset], secret):]
		at = r.offset + r.size
	}
	copy(frame[at:], secret)
}

func putNonce(b *[nonceSize]byte, nonce uint32) {
	binary.LittleEndian.PutUint32(b[nonceSize-4:], nonce)
}
