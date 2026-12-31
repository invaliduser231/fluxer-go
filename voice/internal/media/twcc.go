package media

import (
	"encoding/binary"
	"errors"
	"slices"
	"time"
)

const (
	twccStatusesMax = 400
	twccParseMax    = 512
	twccWindow      = 4096
	twccTick        = 250 * time.Microsecond
	twccReference   = 64 * time.Millisecond

	rtcpFeedback = 205
	rtcpPayload  = 206
	formatTWCC   = 15
)

var errTWCC = errors.New("media: malformed transport feedback")

type arrival struct {
	sequence int64
	at       time.Duration
	received bool
}

// arrivals records the transport-wide sequence numbers of received packets for the feedback.
type arrivals struct {
	unwrap unwrapper[uint16]
	ring   [twccWindow]arrival
	next   int64 // first sequence number no feedback covered yet
	from   int64 // first one the next feedback covers, below next after a late arrival
	count  uint8
	any    bool
	fresh  bool
}

func (a *arrivals) observe(seq uint16, at time.Duration) {
	x := a.unwrap.unwrap(seq)
	if !a.any {
		a.any, a.next, a.from = true, x, x
	}
	slot := &a.ring[uint64(x)%twccWindow]
	if x <= a.unwrap.last-twccWindow || slot.received && slot.sequence == x {
		return
	}
	*slot = arrival{x, at, true}
	a.from = min(a.from, x)
	a.fresh = true
}

func (a *arrivals) pending() int {
	if !a.fresh {
		return 0
	}
	return int(a.unwrap.last + 1 - a.from)
}

// feedback returns the next feedback packet, or nil when everything has been reported.
func (a *arrivals) feedback(ssrc uint32) []byte {
	if !a.fresh {
		return nil
	}
	end := a.unwrap.last + 1
	first := max(a.from, end-twccWindow)
	for ; first < end; first++ {
		if s := a.ring[uint64(first)%twccWindow]; s.received && s.sequence == first {
			break
		}
	}
	if first == end {
		a.fresh, a.next, a.from = false, end, end
		return nil
	}
	base := a.ring[uint64(first)%twccWindow].at.Truncate(twccReference)
	last := base
	deltas := make([]int, 0, twccStatusesMax)
	x := first
	for ; x < end && len(deltas) < twccStatusesMax; x++ {
		s := a.ring[uint64(x)%twccWindow]
		if !s.received || s.sequence != x {
			deltas = append(deltas, notReceived)
			continue
		}
		delta := int((s.at - last) / twccTick)
		if delta < -1<<15 || delta >= 1<<15 {
			break
		}
		deltas = append(deltas, delta)
		last += time.Duration(delta) * twccTick
	}
	a.from = x
	a.next = max(a.next, x)
	a.fresh = x < end
	b := appendTWCC(ssrc, uint16(first), uint32(base/twccReference), a.count, deltas)
	a.count++
	return b
}

const notReceived = 1 << 20

func twccSymbol(delta int) uint16 {
	switch {
	case delta == notReceived:
		return 0
	case delta >= 0 && delta < 1<<8:
		return 1
	}
	return 2
}

func appendTWCC(ssrc uint32, base uint16, reference uint32, count uint8, deltas []int) []byte {
	b := []byte{2<<6 | formatTWCC, rtcpFeedback, 0, 0}
	b = binary.BigEndian.AppendUint32(b, ssrc)
	b = binary.BigEndian.AppendUint32(b, 0)
	b = binary.BigEndian.AppendUint16(b, base)
	b = binary.BigEndian.AppendUint16(b, uint16(len(deltas)))
	b = append(b, byte(reference>>16), byte(reference>>8), byte(reference), count)
	for rest := deltas; len(rest) > 0; {
		run := 1
		for run < len(rest) && run < 1<<13-1 && twccSymbol(rest[run]) == twccSymbol(rest[0]) {
			run++
		}
		if run >= 7 || run == len(rest) {
			b = binary.BigEndian.AppendUint16(b, twccSymbol(rest[0])<<13|uint16(run))
			rest = rest[run:]
			continue
		}
		n := min(7, len(rest))
		chunk := uint16(3) << 14
		for i, d := range rest[:n] {
			chunk |= twccSymbol(d) << (12 - 2*i)
		}
		b = binary.BigEndian.AppendUint16(b, chunk)
		rest = rest[n:]
	}
	for _, d := range deltas {
		switch twccSymbol(d) {
		case 1:
			b = append(b, byte(d))
		case 2:
			b = binary.BigEndian.AppendUint16(b, uint16(int16(d)))
		}
	}
	if pad := -len(b) & 3; pad > 0 {
		b = append(b, make([]byte, pad)...)
		b[len(b)-1] = byte(pad)
		b[0] |= 1 << 5
	}
	binary.BigEndian.PutUint16(b[2:], uint16(len(b)/4-1))
	return b
}

type twccStatus struct {
	sequence uint16
	received bool
	at       time.Duration
}

// parseTWCC parses a feedback packet without its padding.
func parseTWCC(b []byte) ([]twccStatus, error) {
	if len(b) < 20 {
		return nil, errTWCC
	}
	base, count := be16(b[12:]), int(be16(b[14:]))
	at := time.Duration(be32(b[16:])>>8) * twccReference
	b = b[20:]
	if count == 0 || count > twccParseMax {
		return nil, errTWCC
	}
	symbols := make([]uint16, 0, count+14)
	for len(symbols) < count {
		if len(b) < 2 {
			return nil, errTWCC
		}
		chunk := be16(b)
		b = b[2:]
		switch {
		case chunk>>15 == 0:
			run := int(chunk & 0x1FFF)
			if run == 0 || len(symbols)+run > count {
				return nil, errTWCC
			}
			symbols = append(symbols, slices.Repeat([]uint16{chunk >> 13}, run)...)
		case chunk>>14 == 2:
			for i := range 14 {
				symbols = append(symbols, chunk>>(13-i)&1)
			}
		default:
			for i := range 7 {
				symbols = append(symbols, chunk>>(12-2*i)&3)
			}
		}
	}
	out := make([]twccStatus, count)
	for i := range out {
		out[i].sequence = base + uint16(i)
		n := int(symbols[i])
		if n == 0 {
			continue
		}
		if n > 2 || len(b) < n {
			return nil, errTWCC
		}
		if n == 1 {
			at += time.Duration(b[0]) * twccTick
		} else {
			at += time.Duration(int16(be16(b))) * twccTick
		}
		b = b[n:]
		out[i].received, out[i].at = true, at
	}
	return out, nil
}
