package voice

import (
	"errors"
	"time"
)

// ErrOpusPacket is returned for data that is not an Opus packet, or for one whose frames cannot be
// sent in the 20 ms steps the Fluxer voice server needs.
var ErrOpusPacket = errors.New("voice: opus packet cannot be sent")

const opusStep = 20 * time.Millisecond

var silkFrames = [4]time.Duration{10 * time.Millisecond, 20 * time.Millisecond, 40 * time.Millisecond, 60 * time.Millisecond}

func opusFrameDuration(toc byte) time.Duration {
	config := toc >> 3
	switch {
	case config < 12:
		return silkFrames[config&3]
	case config < 16:
		return silkFrames[config&1]
	}
	return 2500 * time.Microsecond << (config & 3)
}

// OpusDuration returns the length of the audio in an Opus packet, or 0 when p is not one.
func OpusDuration(p []byte) time.Duration {
	if len(p) == 0 {
		return 0
	}
	n := 1
	switch p[0] & 3 {
	case 1, 2:
		n = 2
	case 3:
		if len(p) < 2 {
			return 0
		}
		n = int(p[1] & 0x3f)
	}
	return time.Duration(n) * opusFrameDuration(p[0])
}

func opusLength(p []byte) (n, size int, ok bool) {
	if len(p) == 0 {
		return 0, 0, false
	}
	if p[0] < 252 {
		return int(p[0]), 1, true
	}
	if len(p) < 2 {
		return 0, 0, false
	}
	return int(p[1])*4 + int(p[0]), 2, true
}

func appendOpusLength(b []byte, n int) []byte {
	if n < 252 {
		return append(b, byte(n))
	}
	low := 252 + n&3
	return append(b, byte(low), byte((n-low)/4))
}

// opusFrames splits a packet into its frames, following RFC 6716 section 3.2.
func opusFrames(p []byte) ([][]byte, error) {
	if len(p) == 0 {
		return nil, ErrOpusPacket
	}
	body := p[1:]
	switch p[0] & 3 {
	case 0:
		return [][]byte{body}, nil
	case 1:
		if len(body)%2 != 0 {
			return nil, ErrOpusPacket
		}
		return [][]byte{body[:len(body)/2], body[len(body)/2:]}, nil
	case 2:
		n, size, ok := opusLength(body)
		if !ok || size+n > len(body) {
			return nil, ErrOpusPacket
		}
		return [][]byte{body[size : size+n], body[size+n:]}, nil
	}
	return opusManyFrames(body)
}

func opusManyFrames(b []byte) ([][]byte, error) {
	if len(b) == 0 {
		return nil, ErrOpusPacket
	}
	head := b[0]
	count, vbr, padded := int(head&0x3f), head&0x80 != 0, head&0x40 != 0
	b = b[1:]
	if count == 0 {
		return nil, ErrOpusPacket
	}
	pad := 0
	for padded {
		if len(b) == 0 {
			return nil, ErrOpusPacket
		}
		v := int(b[0])
		b = b[1:]
		if v < 255 {
			pad += v
			break
		}
		pad += 254
	}
	if pad > len(b) {
		return nil, ErrOpusPacket
	}
	b = b[:len(b)-pad]
	sizes := make([]int, count)
	if vbr {
		for i := range count - 1 {
			n, size, ok := opusLength(b)
			if !ok {
				return nil, ErrOpusPacket
			}
			sizes[i], b = n, b[size:]
		}
		sizes[count-1] = len(b)
		for _, n := range sizes[:count-1] {
			sizes[count-1] -= n
		}
	} else {
		if len(b)%count != 0 {
			return nil, ErrOpusPacket
		}
		for i := range sizes {
			sizes[i] = len(b) / count
		}
	}
	out := make([][]byte, count)
	for i, n := range sizes {
		if n < 0 || n > len(b) {
			return nil, ErrOpusPacket
		}
		out[i], b = b[:n], b[n:]
	}
	return out, nil
}

// opusSteps turns packets of any length into packets of exactly 20 ms.
type opusSteps struct {
	toc     byte
	pending [][]byte
}

func (s *opusSteps) push(p []byte) ([][]byte, error) {
	frames, err := opusFrames(p)
	if err != nil {
		return nil, err
	}
	d := opusFrameDuration(p[0])
	if d > opusStep {
		return nil, ErrOpusPacket
	}
	toc := p[0] &^ 3
	if toc != s.toc {
		s.toc, s.pending = toc, nil
	}
	if d == opusStep && len(frames) == 1 {
		return [][]byte{p}, nil
	}
	per := int(opusStep / d)
	for _, f := range frames {
		s.pending = append(s.pending, append([]byte(nil), f...))
	}
	var out [][]byte
	for len(s.pending) >= per {
		out = append(out, joinOpus(toc, s.pending[:per]))
		s.pending = s.pending[per:]
	}
	return out, nil
}

func joinOpus(toc byte, frames [][]byte) []byte {
	if len(frames) == 1 {
		return append([]byte{toc}, frames[0]...)
	}
	out := []byte{toc | 3, 0x80 | byte(len(frames))}
	for _, f := range frames[:len(frames)-1] {
		out = appendOpusLength(out, len(f))
	}
	for _, f := range frames {
		out = append(out, f...)
	}
	return out
}
