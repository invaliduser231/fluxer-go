package media

import (
	"encoding/binary"
	"errors"

	"github.com/pion/rtcp"
)

const (
	rtcpSenderReport   = 200
	rtcpReceiverReport = 201

	formatNACK = 1
	formatPLI  = 1
	formatFIR  = 4

	rtcpMembersMax = 64
)

var errRTCP = errors.New("media: malformed RTCP packet")

// feedbackHandler receives the members of an RTCP datagram.
type feedbackHandler interface {
	onSenderReport(*rtcp.SenderReport)
	onReports([]rtcp.ReceptionReport)
	onNACK(ssrc uint32, sequences []uint16)
	onKeyframeRequest(ssrc uint32)
	onTransportCC([]twccStatus)
	onBitrateLimit(ssrc uint32, bps uint64)
}

// splitRTCP returns the members of a compound packet. Only the last one can have padding, which
// is removed.
func splitRTCP(b []byte) ([][]byte, error) {
	var out [][]byte
	for len(b) > 0 {
		if len(b) < 8 || b[0]>>6 != 2 || len(out) == rtcpMembersMax {
			return nil, errRTCP
		}
		n := (int(be16(b[2:])) + 1) * 4
		if n < 8 || n > len(b) {
			return nil, errRTCP
		}
		member := b[:n]
		b = b[n:]
		if member[0]&0x20 != 0 {
			pad := int(member[n-1])
			if len(b) > 0 || pad == 0 || pad > n-4 {
				return nil, errRTCP
			}
			member = member[:n-pad]
			member[0] &^= 0x20
			binary.BigEndian.PutUint16(member[2:], uint16(len(member)/4-1))
		}
		out = append(out, member)
	}
	return out, nil
}

// readRTCP parses a datagram completely before it reports any member.
func readRTCP(b []byte, h feedbackHandler) error {
	members, err := splitRTCP(b)
	if err != nil {
		return err
	}
	calls := make([]func(), 0, len(members))
	for _, m := range members {
		call, err := parseRTCP(m, h)
		if err != nil {
			return err
		}
		if call != nil {
			calls = append(calls, call)
		}
	}
	for _, call := range calls {
		call()
	}
	return nil
}

func parseRTCP(m []byte, h feedbackHandler) (func(), error) {
	format := m[0] & 0x1F
	switch {
	case m[1] == rtcpSenderReport:
		p := new(rtcp.SenderReport)
		return func() { h.onSenderReport(p); h.onReports(p.Reports) }, p.Unmarshal(m)
	case m[1] == rtcpReceiverReport:
		p := new(rtcp.ReceiverReport)
		return func() { h.onReports(p.Reports) }, p.Unmarshal(m)
	case m[1] == rtcpFeedback && format == formatNACK:
		p := new(rtcp.TransportLayerNack)
		return func() {
			for _, pair := range p.Nacks {
				h.onNACK(p.MediaSSRC, pair.PacketList())
			}
		}, p.Unmarshal(m)
	case m[1] == rtcpFeedback && format == formatTWCC:
		statuses, err := parseTWCC(m)
		return func() { h.onTransportCC(statuses) }, err
	case m[1] == rtcpPayload && format == formatPLI:
		p := new(rtcp.PictureLossIndication)
		return func() { h.onKeyframeRequest(p.MediaSSRC) }, p.Unmarshal(m)
	case m[1] == rtcpPayload && format == formatFIR:
		p := new(rtcp.FullIntraRequest)
		return func() {
			for _, e := range p.FIR {
				h.onKeyframeRequest(e.SSRC)
			}
		}, p.Unmarshal(m)
	case m[1] == rtcpPayload && format == formatTWCC && len(m) >= 16 && string(m[12:16]) == "REMB":
		p := new(rtcp.ReceiverEstimatedMaximumBitrate)
		return func() {
			for _, ssrc := range p.SSRCs {
				h.onBitrateLimit(ssrc, uint64(p.Bitrate))
			}
		}, p.Unmarshal(m)
	}
	return nil, nil
}
