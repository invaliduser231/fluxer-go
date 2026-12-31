package media

import (
	"bytes"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
)

func TestRTPMatchesPion(t *testing.T) {
	want := &rtpPacket{
		payloadType: 101, marker: true, sequence: 65535, timestamp: 1 << 31, ssrc: 7, payload: []byte("payload"),
		extensions: []extension{{extRID, []byte("s100")}, {extTransportCC, []byte{1, 2}}},
	}
	b := appendRTP(nil, want)
	var other rtp.Packet
	if err := other.Unmarshal(b); err != nil {
		t.Fatal(err)
	}
	if !other.Marker || other.PayloadType != 101 || other.SequenceNumber != 65535 || other.Timestamp != 1<<31 ||
		string(other.GetExtension(extRID)) != "s100" || string(other.Payload) != "payload" {
		t.Fatalf("pion reads %+v", other)
	}
	got, err := parseRTP(b)
	if err != nil || !bytes.Equal(appendRTP(nil, got), b) {
		t.Fatalf("got %+v, %v", got, err)
	}
	probe := append(appendRTP(nil, &rtpPacket{payloadType: payloadProbe, ssrc: 7}), 0, 0, 3)
	probe[0] |= 0x20
	if got, err := parseRTP(probe); err != nil || len(got.payload) != 0 {
		t.Fatalf("a probe parses as %+v, %v", got, err)
	}
	for i := range b[:len(b)-len(want.payload)] {
		if _, err := parseRTP(b[:i]); err == nil {
			t.Fatalf("accepted %d of %d header bytes", i, len(b))
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(appendRTP(nil, &rtpPacket{ssrc: 1, extensions: []extension{{5, []byte{1, 2}}}, payload: []byte{1}}))
	f.Add(appendTWCC(1, 2, 3, 4, []int{1, notReceived, 300, -5}))
	f.Add(appendRED(nil, 120, []byte{1, 2}, []byte{3}))
	f.Fuzz(func(_ *testing.T, b []byte) {
		if p, err := parseRTP(b); err == nil {
			item := newFECItem(p)
			_, _ = item.packet(1)
		}
		_ = readRTCP(b, new(feedbackLog))
		_, _, _ = splitRED(b)
		var d fecDecoder
		d.media(&rtpPacket{sequence: 1, payload: []byte{1}})
		_, _ = d.parity(1, b)
	})
}

func TestRED(t *testing.T) {
	big := bytes.Repeat([]byte{9}, 700)
	for _, previous := range [][]byte{nil, {1, 2, 3}, big} {
		b := appendRED(nil, 120, []byte("now"), previous)
		if len(b) != redLen([]byte("now"), previous) {
			t.Fatalf("wrong length %d", len(b))
		}
		primary, repeated, err := splitRED(b)
		if err != nil || string(primary) != "now" || !bytes.Equal(repeated, previous) {
			t.Fatalf("got %q %q %v", primary, repeated, err)
		}
	}
	if b := appendRED(nil, 120, []byte{1}, []byte{2, 3}); !bytes.Equal(b, []byte{0xF8, 0x0F, 0x00, 0x02, 0x78, 2, 3, 1}) {
		t.Fatalf("got %x", b)
	}
}

func TestTransportFeedbackRoundTrip(t *testing.T) {
	rnd := rand.New(rand.NewPCG(3, 3))
	var a arrivals
	sent := make(map[uint16]time.Duration)
	reported := make(map[uint16]time.Duration)
	seq, at := uint16(65000), 90*time.Second
	var late []uint16
	collect := func() {
		for b := a.feedback(77); b != nil; b = a.feedback(77) {
			if len(b) >= datagramLenMax || len(b)%4 != 0 {
				t.Fatalf("feedback of %d bytes", len(b))
			}
			var other rtcp.TransportLayerCC
			if err := other.Unmarshal(b); err != nil {
				t.Fatalf("pion refuses the feedback: %v", err)
			}
			members, err := splitRTCP(b)
			if err != nil {
				t.Fatal(err)
			}
			statuses, err := parseTWCC(members[0])
			if err != nil {
				t.Fatal(err)
			}
			received := 0
			for _, s := range statuses {
				if s.received {
					received++
					reported[s.sequence] = s.at
				}
			}
			if len(statuses) != int(other.PacketStatusCount) || received != len(other.RecvDeltas) {
				t.Fatalf("pion reads %d of %d, we read %d of %d", len(other.RecvDeltas), other.PacketStatusCount, received, len(statuses))
			}
		}
	}
	for range 3000 {
		seq++
		at += time.Duration(rnd.IntN(3000)) * time.Microsecond
		switch rnd.IntN(20) {
		case 0:
			continue
		case 1:
			late = append(late, seq)
			continue
		case 2:
			at += time.Duration(rnd.IntN(200)) * time.Millisecond
		}
		sent[seq] = at
		a.observe(seq, at)
		if len(late) > 0 && rnd.IntN(4) == 0 {
			sent[late[0]] = at
			a.observe(late[0], at)
			late = late[1:]
		}
		if rnd.IntN(100) == 0 {
			collect()
		}
	}
	at += time.Minute
	seq++
	sent[seq] = at
	a.observe(seq, at)
	collect()
	if len(reported) != len(sent) {
		t.Fatalf("reported %d of %d packets", len(reported), len(sent))
	}
	for seq, at := range sent {
		if d := reported[seq] - at; d < -time.Millisecond || d > time.Millisecond {
			t.Fatalf("packet %d is reported %v off", seq, d)
		}
	}
}

type feedbackLog struct {
	calls []string
	lost  []uint16
	ssrcs []uint32
	limit uint64
}

func (l *feedbackLog) onSenderReport(*rtcp.SenderReport) { l.calls = append(l.calls, "sr") }
func (l *feedbackLog) onReports(r []rtcp.ReceptionReport) {
	if len(r) > 0 {
		l.calls = append(l.calls, "rr")
	}
}
func (l *feedbackLog) onNACK(_ uint32, s []uint16) {
	l.calls, l.lost = append(l.calls, "nack"), append(l.lost, s...)
}
func (l *feedbackLog) onKeyframeRequest(ssrc uint32) {
	l.calls, l.ssrcs = append(l.calls, "key"), append(l.ssrcs, ssrc)
}
func (l *feedbackLog) onTransportCC([]twccStatus) { l.calls = append(l.calls, "twcc") }
func (l *feedbackLog) onBitrateLimit(_ uint32, bps uint64) {
	l.calls, l.limit = append(l.calls, "remb"), bps
}

func TestReadRTCP(t *testing.T) {
	var b []byte
	for _, p := range []rtcp.Packet{
		&rtcp.SenderReport{SSRC: 1},
		&rtcp.ReceiverReport{SSRC: 1, Reports: []rtcp.ReceptionReport{{SSRC: 2}}},
		&rtcp.TransportLayerNack{SenderSSRC: 1, MediaSSRC: 2, Nacks: rtcp.NackPairsFromSequenceNumbers([]uint16{65535, 0, 40})},
		&rtcp.PictureLossIndication{SenderSSRC: 1, MediaSSRC: 5},
		&rtcp.FullIntraRequest{SenderSSRC: 1, FIR: []rtcp.FIREntry{{SSRC: 6}, {SSRC: 7}}},
		&rtcp.ReceiverEstimatedMaximumBitrate{SenderSSRC: 1, Bitrate: 1 << 20, SSRCs: []uint32{5}},
	} {
		m, err := p.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		b = append(b, m...)
	}
	// A long-term reference acknowledgement is Fluxer's own and must not spoil the datagram.
	b = append(b, 0x8F, 206, 0, 6, 0, 0, 0, 1, 0, 0, 0, 5, 'L', 'T', 'R', '1', 0, 0, 0, 0, 0, 0, 0, 9, 0, 0, 0, 0)
	b = append(b, appendTWCC(1, 1, 1, 0, []int{1})...)
	log := new(feedbackLog)
	if err := readRTCP(bytes.Clone(b), log); err != nil {
		t.Fatal(err)
	}
	if want := []string{"sr", "rr", "nack", "nack", "key", "key", "key", "remb", "twcc"}; !slices.Equal(log.calls, want) {
		t.Fatalf("got %v", log.calls)
	}
	if !slices.Equal(log.lost, []uint16{65535, 0, 40}) || !slices.Equal(log.ssrcs, []uint32{5, 6, 7}) || log.limit != 1<<20 {
		t.Fatalf("got %+v", log)
	}
	log = new(feedbackLog)
	if err := readRTCP(append(b, 0x81, 200, 0, 9), log); err == nil || len(log.calls) != 0 {
		t.Fatalf("a malformed member was ignored: %v", log.calls)
	}
}

func TestFECRepairsLosses(t *testing.T) {
	rnd := rand.New(rand.NewPCG(5, 5))
	var e fecEncoder
	var d fecDecoder
	params := &fecParams{loss: 0.1, residual: 0.05, frames: 2}
	seq := uint16(65500)
	total, lost, repaired, parities := 0, 0, 0, 0
	missing := make(map[uint16]*rtpPacket)
	accept := func(got []*rtpPacket) {
		for _, p := range got {
			want := missing[p.sequence]
			if want == nil || !bytes.Equal(appendRTP(nil, p), appendRTP(nil, want)) {
				t.Fatalf("rebuilt %+v, want %+v", p, want)
			}
			delete(missing, p.sequence)
			repaired++
		}
	}
	for frame := range 400 {
		n := rnd.IntN(12) + 1
		for i := range n {
			p := &rtpPacket{
				payloadType: 107, marker: i == n-1, sequence: seq, timestamp: uint32(frame) * 3000, ssrc: 9,
				payload: bytes.Repeat([]byte{byte(seq)}, rnd.IntN(900)+1),
			}
			if rnd.IntN(2) == 0 {
				p.extensions = []extension{{extRID, []byte("100")}}
			}
			seq++
			total++
			out := e.push(p, params)
			if rnd.IntN(100) < 5 {
				lost++
				missing[p.sequence] = p
			} else {
				accept(d.media(p))
			}
			for _, parity := range out {
				parities++
				got, err := d.parity(9, parity.marshal())
				if err != nil {
					t.Fatal(err)
				}
				accept(got)
			}
		}
	}
	if repaired*10 < lost*7 {
		t.Errorf("repaired %d of %d", repaired, lost)
	}
	if parities*2 > total+400 {
		t.Errorf("%d parity packets for %d", parities, total)
	}
	if len(d.items) > 2*fecWindow || len(d.pending) > fecPendingMax {
		t.Errorf("the decoder keeps %d packets and %d parities", len(d.items), len(d.pending))
	}
}

func TestLossHistoryDecidesOnFEC(t *testing.T) {
	var h lossHistory
	now := time.Now()
	observe := func(seconds, lost int) {
		for range seconds * 10 {
			now = now.Add(100 * time.Millisecond)
			h.observe(now, 20-lost, lost)
		}
	}
	observe(3, 0)
	if h.params(80*time.Millisecond, 30) != nil {
		t.Fatal("FEC without loss")
	}
	observe(1, 2)
	observe(5, 0)
	if p := h.params(80*time.Millisecond, 30); p == nil || p.loss < 0.05 || p.frames != 2 {
		t.Fatalf("got %+v after a second of loss", p)
	}
	if h.params(10*time.Millisecond, 30) != nil {
		t.Fatal("FEC on a short round trip")
	}
	observe(12, 0)
	if p := h.params(80*time.Millisecond, 30); p != nil {
		t.Fatalf("the loss is not forgotten: %+v", p)
	}
}

func TestEstimatorFollowsTheNetwork(t *testing.T) {
	run := func(capacity float64, lossEvery int) (rate int) {
		epoch := time.Now()
		e := newEstimator()
		now, free := epoch, epoch
		offered := 6_000_000.0
		const size = 1100
		for i := range 20_000 {
			now = now.Add(time.Duration(size * 8 / offered * float64(time.Second)))
			if lossEvery > 0 && i%lossEvery == 0 {
				e.lose()
			} else {
				if free.Before(now) {
					free = now
				}
				free = free.Add(time.Duration(size * 8 / capacity * float64(time.Second)))
				if free.Sub(now) > 300*time.Millisecond {
					free = free.Add(-time.Duration(size * 8 / capacity * float64(time.Second)))
					e.lose()
				} else {
					e.ack(now, now, free.Sub(epoch), epoch, size)
				}
			}
			e.update(now, 50*time.Millisecond)
		}
		return e.bitrate()
	}
	if got := run(50_000_000, 0); got < 6_000_000 {
		t.Errorf("got %d on a fast network, want at least what is sent", got)
	}
	if got := run(1_000_000, 0); got > 2_000_000 || got < 300_000 {
		t.Errorf("got %d on a 1 Mbit/s network", got)
	}
	if got := run(50_000_000, 100); got < 2_500_000 {
		t.Errorf("got %d with 1%% loss", got)
	}
}

func videoPackets(first uint16, timestamp uint32, n int, key bool) []*videoPacket {
	out := make([]*videoPacket, n)
	for i := range out {
		out[i] = &videoPacket{VP8, timestamp, i == n-1, key, []byte{byte(first) + byte(i)}}
	}
	return out
}

func TestNACKSkipsTheKeyframeOnItsStream(t *testing.T) {
	v := newVideoReceiver()
	now := time.Now()
	v.insertKeyframe(10, videoPackets(10, 100, 3, true))
	if got := v.drain(now); len(got) != 1 {
		t.Fatalf("got %d frames", len(got))
	}
	insert := func(first uint16, ts uint32, packets []*videoPacket, skip int) {
		for i, p := range packets {
			if i != skip {
				v.insert(first+uint16(i), p)
			}
		}
	}
	// Frame 13-15 loses packet 14, the keyframe 16-19 is still on its way, then 20-21 arrives.
	insert(13, 200, videoPackets(13, 200, 3, false), 1)
	v.incoming[300] = 1
	insert(20, 400, videoPackets(20, 400, 2, false), -1)
	if got := v.drain(now); len(got) != 0 {
		t.Fatal("delivered over a gap")
	}
	v.missing(now, 0)
	if got := v.missing(now.Add(20*time.Millisecond), 0); !slices.Equal(got, []uint16{14}) {
		t.Fatalf("requested %v", got)
	}
	if got := v.missing(now.Add(21*time.Millisecond), 50*time.Millisecond); got != nil {
		t.Fatalf("requested %v again within a round trip", got)
	}
	delete(v.incoming, 300)
	v.insertKeyframe(16, videoPackets(16, 300, 4, true))
	got := v.drain(now)
	if len(got) != 2 || !got[0].key || got[0].lost == 0 || got[1].timestamp != 400 || v.bytes != 0 || len(v.packets) != 0 {
		t.Fatalf("got %+v with %d packets left", got, len(v.packets))
	}
}

func TestVideoReceiverIsBounded(t *testing.T) {
	v := newVideoReceiver()
	now := time.Now()
	for i := range 40_000 {
		v.insert(uint16(i), &videoPacket{VP8, uint32(i), true, false, make([]byte, 1100)})
		if i%100 == 0 {
			v.missing(now, 0)
		}
		if len(v.packets) > videoPacketsMax || v.bytes > videoBytesMax || len(v.nacks) > videoPacketsMax {
			t.Fatalf("%d packets with %d bytes", len(v.packets), v.bytes)
		}
	}
	first := uint16(40_000 % 65536)
	v.insertKeyframe(first, videoPackets(first, 50_000, framePacketsMax, true))
	if got := v.drain(now); len(got) != 1 || len(got[0].payloads) != framePacketsMax {
		t.Fatalf("the keyframe did not get through: %d", len(got))
	}
}

func TestAudioReceiverRestarts(t *testing.T) {
	var a audioReceiver
	now := time.Now()
	push := func(seq uint16) int {
		must(t, a.push(&rtpPacket{payloadType: 120, sequence: seq, payload: []byte{1}}, now))
		return len(a.pop(now, time.Minute))
	}
	if push(5000) != 1 || push(5001) != 1 || push(5001) != 0 {
		t.Fatal("wrong start")
	}
	if push(100) != 0 || push(101) != 1 || push(102) != 1 {
		t.Fatal("the stream did not start over")
	}
}
