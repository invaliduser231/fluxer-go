package media

import (
	"encoding/binary"
	"errors"
)

const (
	kindRTP  = 0x00
	kindRTX  = 0x01
	kindRTCP = 0x02
	kindFEC  = 0x04

	streamKeyframe = 0x03
)

const (
	extAudioLevel   = 1
	extTransportCC  = 5
	extDependency   = 6
	extRID          = 11
	extRepairedRID  = 12
	extensionsMax   = 3
	extensionLenMax = 16

	payloadProbe = 96
	payloadFEC   = 111
	payloadRED   = 122

	rtpHeaderLen = 12
	audioClock   = 48_000
	videoClock   = 90_000
)

var errRTP = errors.New("media: malformed RTP packet")

type extension struct {
	id    uint8
	value []byte
}

type rtpPacket struct {
	payloadType uint8
	marker      bool
	sequence    uint16
	timestamp   uint32
	ssrc        uint32
	extensions  []extension
	payload     []byte
}

func (p *rtpPacket) extension(id uint8) []byte {
	for _, e := range p.extensions {
		if e.id == id {
			return e.value
		}
	}
	return nil
}

func (p *rtpPacket) transportCC() (uint16, bool) {
	v := p.extension(extTransportCC)
	if len(v) != 2 {
		return 0, false
	}
	return be16(v), true
}

func extensionsLen(exts []extension) int {
	if len(exts) == 0 {
		return 0
	}
	n := 0
	for _, e := range exts {
		n += 1 + len(e.value)
	}
	return 4 + (n+3)/4*4
}

// appendRTP appends the packet to b.
func appendRTP(b []byte, p *rtpPacket) []byte {
	first, second := byte(2<<6), p.payloadType
	if len(p.extensions) > 0 {
		first |= 1 << 4
	}
	if p.marker {
		second |= 1 << 7
	}
	b = append(b, first, second)
	b = binary.BigEndian.AppendUint16(b, p.sequence)
	b = binary.BigEndian.AppendUint32(b, p.timestamp)
	b = binary.BigEndian.AppendUint32(b, p.ssrc)
	if len(p.extensions) > 0 {
		b = binary.BigEndian.AppendUint16(b, 0xBEDE)
		b = binary.BigEndian.AppendUint16(b, uint16(extensionsLen(p.extensions)/4-1))
		start := len(b)
		b = appendExtensions(b, p.extensions)
		for (len(b)-start)%4 != 0 {
			b = append(b, 0)
		}
	}
	return append(b, p.payload...)
}

func appendExtensions(b []byte, exts []extension) []byte {
	for _, e := range exts {
		b = append(b, e.id<<4|uint8(len(e.value)-1))
		b = append(b, e.value...)
	}
	return b
}

func parseExtensions(b []byte) ([]extension, error) {
	var out []extension
	for len(b) > 0 {
		id, n := b[0]>>4, int(b[0]&0x0F)+1
		if b[0] == 0 {
			b = b[1:]
			continue
		}
		if id == 15 {
			break
		}
		if 1+n > len(b) {
			return nil, errRTP
		}
		out = append(out, extension{id, b[1 : 1+n]})
		b = b[1+n:]
	}
	return out, nil
}

// parseRTP parses a packet. The result references b. A packet that is only padding has an
// empty payload.
func parseRTP(b []byte) (*rtpPacket, error) {
	if len(b) < rtpHeaderLen || b[0]>>6 != 2 {
		return nil, errRTP
	}
	p := &rtpPacket{
		payloadType: b[1] & 0x7F, marker: b[1]&0x80 != 0,
		sequence: be16(b[2:]), timestamp: be32(b[4:]), ssrc: be32(b[8:]),
	}
	rest := b[rtpHeaderLen:]
	if csrcs := int(b[0]&0x0F) * 4; csrcs > len(rest) {
		return nil, errRTP
	} else {
		rest = rest[csrcs:]
	}
	if b[0]&0x10 != 0 {
		if len(rest) < 4 {
			return nil, errRTP
		}
		n := int(be16(rest[2:])) * 4
		if 4+n > len(rest) {
			return nil, errRTP
		}
		if be16(rest) == 0xBEDE {
			var err error
			if p.extensions, err = parseExtensions(rest[4 : 4+n]); err != nil {
				return nil, err
			}
		}
		rest = rest[4+n:]
	}
	if b[0]&0x20 != 0 {
		if len(rest) == 0 || rest[len(rest)-1] == 0 || int(rest[len(rest)-1]) > len(rest) {
			return nil, errRTP
		}
		rest = rest[:len(rest)-int(rest[len(rest)-1])]
	}
	if p.ssrc == 0 {
		return nil, errRTP
	}
	p.payload = rest
	return p, nil
}

// unwrapper extends sequence numbers or timestamps so that they never wrap.
type unwrapper[T uint16 | uint32] struct {
	last    int64
	started bool
}

func (u *unwrapper[T]) peek(v T) int64 {
	if !u.started {
		return int64(v)
	}
	span := int64(^T(0)) + 1
	delta := int64(v - T(u.last))
	if delta >= span/2 {
		delta -= span
	}
	return u.last + delta
}

func (u *unwrapper[T]) unwrap(v T) int64 {
	x := u.peek(v)
	if !u.started || x > u.last {
		u.last, u.started = x, true
	}
	return x
}
