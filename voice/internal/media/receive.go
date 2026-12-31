package media

import (
	"bufio"
	"io"
	"time"

	"github.com/pion/rtcp"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/quicvarint"
)

const (
	keyframeReadTimeout = 5 * time.Second
	keyframeReadersMax  = 8

	repairAge = time.Second
)

func (p *Plane) readDatagrams() {
	for {
		b, err := p.t.conn.ReceiveDatagram(p.ctx)
		if err != nil {
			return
		}
		select {
		case p.in <- inbound{b, time.Now()}:
		default:
			p.counters.overflow.Add(1)
		}
	}
}

func (p *Plane) acceptKeyframes() {
	slots := make(chan struct{}, keyframeReadersMax)
	for {
		stream, err := p.t.conn.AcceptUniStream(p.ctx)
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
			if p.spawn(func() { p.readKeyframe(stream); <-slots }) {
				continue
			}
		default:
		}
		stream.CancelRead(0)
	}
}

func (p *Plane) readKeyframe(stream *quic.ReceiveStream) {
	_ = stream.SetReadDeadline(time.Now().Add(keyframeReadTimeout))
	defer stream.CancelRead(0)
	r := bufio.NewReaderSize(io.LimitReader(stream, keyframeLenMax+1), 16<<10)
	head := make([]byte, 5)
	if _, err := io.ReadFull(r, head); err != nil || head[0] != streamKeyframe {
		p.counters.malformed.Add(1)
		return
	}
	ssrc := be32(head[1:])
	group, err := quicvarint.Read(r)
	if err != nil || group > 1<<32-1 {
		p.counters.malformed.Add(1)
		return
	}
	if !p.keyframeOpened(ssrc, uint32(group)) {
		p.counters.unrouted.Add(1)
		return
	}
	packets, err := readKeyframePackets(r, ssrc, uint32(group))
	if err != nil {
		p.counters.malformed.Add(1)
	}
	p.keyframeRead(ssrc, uint32(group), packets)
}

func readKeyframePackets(r *bufio.Reader, ssrc, timestamp uint32) ([]*rtpPacket, error) {
	var out []*rtpPacket
	for {
		n, err := quicvarint.Read(r)
		if err == io.EOF && len(out) > 0 {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if n == 0 || n >= datagramLenMax || len(out) == framePacketsMax {
			return nil, errRTP
		}
		b := make([]byte, n)
		if _, err := io.ReadFull(r, b); err != nil {
			return nil, err
		}
		packet, err := parseRTP(b)
		if err != nil {
			return nil, err
		}
		if packet.ssrc != ssrc || packet.timestamp != timestamp || len(packet.payload) == 0 ||
			len(out) > 0 && packet.sequence != out[len(out)-1].sequence+1 {
			return nil, errRTP
		}
		out = append(out, packet)
	}
}

func (p *Plane) keyframeOpened(ssrc, timestamp uint32) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	r := p.remotes[ssrc]
	if r == nil || r.video == nil {
		return false
	}
	r.video.incoming[timestamp]++
	return true
}

func (p *Plane) keyframeRead(ssrc, timestamp uint32, packets []*rtpPacket) {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.signal()
	r := p.remotes[ssrc]
	if r == nil || r.video == nil {
		return
	}
	v := r.video
	if v.incoming[timestamp]--; v.incoming[timestamp] <= 0 {
		delete(v.incoming, timestamp)
	}
	if len(packets) == 0 {
		v.wanted = v.wanted || !v.ready
		return
	}
	now := time.Now()
	frame := make([]*videoPacket, len(packets))
	for i, packet := range packets {
		codec, ok := p.types[packet.payloadType]
		if !ok || !codec.Video() {
			p.counters.unrouted.Add(1)
			return
		}
		p.counters.received.Add(1)
		r.reception.observe(packet.sequence, packet.timestamp, now.Sub(p.epoch))
		frame[i] = &videoPacket{codec, packet.timestamp, i == len(packets)-1, true, packet.payload}
	}
	p.activeAt = now
	v.insertKeyframe(packets[0].sequence, frame)
	p.drainVideo(r, now)
}

// loop handles everything that arrives and all timers.
func (p *Plane) loop() {
	timer := time.NewTimer(tickIdle)
	defer timer.Stop()
	due := time.Now()
	for {
		select {
		case <-p.ctx.Done():
			return
		case m := <-p.in:
			p.onDatagram(m)
		case ssrc := <-p.t.requests:
			p.onKeyframeRequest(ssrc)
		case <-p.wake:
			due = time.Time{}
		case <-timer.C:
		}
		if now := time.Now(); !now.Before(due) {
			wait := p.tick(now)
			due = now.Add(wait)
			timer.Reset(wait)
		}
	}
}

func (p *Plane) onDatagram(m inbound) {
	if len(m.datagram) < 2 || len(m.datagram) > datagramLenMax {
		p.counters.malformed.Add(1)
		return
	}
	kind, body := m.datagram[0], m.datagram[1:]
	if kind == kindRTCP {
		if err := readRTCP(body, p); err != nil {
			p.counters.malformed.Add(1)
		}
		return
	}
	if kind != kindRTP && kind != kindRTX && kind != kindFEC {
		p.counters.malformed.Add(1)
		return
	}
	packet, err := parseRTP(body)
	if err != nil {
		p.counters.malformed.Add(1)
		return
	}
	p.counters.received.Add(1)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.activeAt = m.at; packet.extensions != nil {
		if seq, ok := packet.transportCC(); ok {
			p.arrivals.observe(seq, m.at.Sub(p.epoch))
		}
	}
	if len(packet.payload) == 0 {
		return
	}
	switch kind {
	case kindRTP:
		p.onMedia(packet, m.at, true)
	case kindRTX:
		p.onRepair(packet, m.at)
	case kindFEC:
		p.onParity(packet, m.at)
	}
}

func (p *Plane) onMedia(packet *rtpPacket, now time.Time, counted bool) {
	r := p.remotes[packet.ssrc]
	if r == nil {
		p.counters.unrouted.Add(1)
		return
	}
	codec := p.types[packet.payloadType]
	if r.video == nil {
		if codec != Opus && packet.payloadType != payloadRED {
			p.counters.unrouted.Add(1)
			return
		}
		r.reception.observe(packet.sequence, packet.timestamp, now.Sub(p.epoch))
		if err := r.audio.push(packet, now); err != nil {
			p.counters.malformed.Add(1)
			return
		}
		p.drainAudio(r, now)
		return
	}
	if !codec.Video() {
		p.counters.unrouted.Add(1)
		return
	}
	if counted {
		r.reception.observe(packet.sequence, packet.timestamp, now.Sub(p.epoch))
	}
	p.onVideo(r, codec, packet)
	p.drainVideo(r, now)
}

func (p *Plane) onVideo(r *remote, codec Codec, packet *rtpPacket) {
	v := r.video
	if !v.insert(packet.sequence, &videoPacket{codec, packet.timestamp, packet.marker, startsKeyframe(codec, packet), packet.payload}) {
		return
	}
	if p.t.caps&capVideoFEC == 0 {
		return
	}
	for _, rebuilt := range v.fec.media(packet) {
		p.onRebuilt(r, rebuilt)
	}
}

func (p *Plane) onRebuilt(r *remote, packet *rtpPacket) {
	codec := p.types[packet.payloadType]
	if codec.Video() && len(packet.payload) > 0 && !r.video.has(packet.sequence) {
		p.counters.recovered.Add(1)
		r.video.insert(packet.sequence, &videoPacket{codec, packet.timestamp, packet.marker, startsKeyframe(codec, packet), packet.payload})
	}
}

func (p *Plane) onRepair(packet *rtpPacket, now time.Time) {
	r := p.repairs[packet.ssrc]
	payloadType, ok := p.rtxTypes[packet.payloadType]
	if r == nil || !ok {
		p.counters.unrouted.Add(1)
		return
	}
	if len(packet.payload) < 3 {
		return
	}
	packet.sequence, packet.payload = be16(packet.payload), packet.payload[2:]
	packet.ssrc, packet.payloadType = r.SSRC, payloadType
	if !r.video.has(packet.sequence) {
		p.onMedia(packet, now, false)
	}
}

func (p *Plane) onParity(packet *rtpPacket, now time.Time) {
	r := p.remotes[packet.ssrc]
	if r == nil || r.video == nil || packet.payloadType != payloadFEC || p.t.caps&capVideoFEC == 0 {
		p.counters.unrouted.Add(1)
		return
	}
	rebuilt, err := r.video.fec.parity(r.SSRC, packet.payload)
	if err != nil {
		p.counters.malformed.Add(1)
		return
	}
	for _, packet := range rebuilt {
		p.onRebuilt(r, packet)
	}
	p.drainVideo(r, now)
}

func (p *Plane) drainAudio(r *remote, now time.Time) {
	for _, a := range r.audio.pop(now, p.cfg.MaxAudioWait) {
		p.deliverFrame(r, Frame{
			Codec: Opus, Timestamp: a.timestamp, CaptureTime: r.reception.capture(a.timestamp),
			Lost: a.lost, Level: a.level, HasLevel: a.hasLevel,
		}, [][]byte{a.payload}, a.at)
	}
}

func (p *Plane) drainVideo(r *remote, now time.Time) {
	for _, f := range r.video.drain(now) {
		if !p.deliverFrame(r, Frame{
			Codec: f.codec, Timestamp: f.timestamp, CaptureTime: r.reception.capture(f.timestamp), Keyframe: f.key, Lost: f.lost,
		}, f.payloads, now) {
			r.video.lose()
			return
		}
	}
}

// tick runs the timers and returns the time until the next run.
func (p *Plane) tick(now time.Time) time.Duration {
	sources := p.allSources()
	tail := false
	for _, s := range sources {
		p.sendTail(s, now)
		if r := s.report(now, p.epoch.Add(now.Sub(p.epoch))); r != nil {
			p.sendRTCP(r)
		}
		s.mu.Lock()
		tail = tail || s.tail > 0 || now.Sub(s.lastSent) < busyFor
		s.mu.Unlock()
	}
	p.receiveTimers(now)
	if p.up.tripped(now) {
		p.spawn(func() { p.t.shut(CloseTransportFailure, "media circuit breaker", nil) })
		return tickIdle
	}
	if now.Sub(p.statsAt) >= statsTick {
		p.statsAt = now
		if p.cfg.OnStats != nil {
			p.deliver.push(event{call: func() { p.cfg.OnStats(p.Stats()) }})
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if tail || now.Sub(p.activeAt) < busyFor {
		return tickBusy
	}
	return tickIdle
}

func (p *Plane) receiveTimers(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ssrc == 0 {
		return
	}
	if now.Sub(p.feedbackAt) >= feedbackTick || p.arrivals.pending() >= twccStatusesMax/2 {
		p.feedbackAt = now
		p.rtt = p.t.RTT()
		p.up.setRTT(p.rtt)
		for b := p.arrivals.feedback(p.ssrc); b != nil; b = p.arrivals.feedback(p.ssrc) {
			p.up.sendRealtime(outgoing{datagram: append([]byte{kindRTCP}, b...)})
		}
	}
	wait := p.cfg.MaxVideoWait
	if wait == 0 {
		wait = repairWait(p.rtt)
	}
	for _, r := range p.remotes {
		if r.video == nil {
			p.drainAudio(r, now)
			continue
		}
		if lost := r.video.missing(now, p.rtt); len(lost) > 0 {
			p.sendRTCP(&rtcp.TransportLayerNack{
				SenderSSRC: p.ssrc, MediaSSRC: r.SSRC, Nacks: rtcp.NackPairsFromSequenceNumbers(lost),
			})
		}
		r.video.expire(now, wait)
		p.drainVideo(r, now)
		if r.video.keyframeDue(now) && !p.t.requestKeyframe(r.SSRC) {
			r.video.wanted = true
		}
	}
	if now.Sub(p.reportAt) >= reportTick {
		p.reportAt = now
		p.sendReports(now)
	}
}

func (p *Plane) sendReports(now time.Time) {
	var reports []rtcp.ReceptionReport
	flush := func() {
		if len(reports) > 0 {
			p.sendRTCP(&rtcp.ReceiverReport{SSRC: p.ssrc, Reports: reports})
		}
		reports = nil
	}
	for _, r := range p.remotes {
		if r.reception.received == r.reception.counted {
			continue
		}
		if reports = append(reports, r.reception.report(r.SSRC, now)); len(reports) == 31 {
			flush()
		}
	}
	flush()
}

func (p *Plane) sendRTCP(packet rtcp.Packet) {
	b, err := packet.Marshal()
	if err != nil {
		if p.log != nil {
			p.log.Error("media: encode RTCP", "error", err)
		}
		return
	}
	p.up.sendRealtime(outgoing{datagram: append([]byte{kindRTCP}, b...)})
}

func (p *Plane) onSenderReport(r *rtcp.SenderReport) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if s := p.remotes[r.SSRC]; s != nil {
		s.reception.senderReport(r.NTPTime, r.RTPTime, time.Now())
	}
}

func (p *Plane) onReports([]rtcp.ReceptionReport) {}

func (p *Plane) onNACK(ssrc uint32, sequences []uint16) {
	s := p.source(ssrc)
	if s == nil {
		return
	}
	p.mu.Lock()
	age := max(repairAge, 3*p.rtt)
	p.mu.Unlock()
	for _, seq := range sequences {
		p.repair(s, seq, time.Now(), age)
	}
}

func (p *Plane) onKeyframeRequest(ssrc uint32) {
	s := p.source(ssrc)
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Codec.Video() {
		p.askKeyframe(s)
	}
}

func (p *Plane) onTransportCC(statuses []twccStatus) { p.up.feedback(time.Now(), statuses) }

func (p *Plane) onBitrateLimit(ssrc uint32, bps uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sources[ssrc] != nil {
		p.advice[ssrc] = advice{int(bps), time.Now()}
	}
}
