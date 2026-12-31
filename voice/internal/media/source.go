package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/pion/rtcp"
	"github.com/quic-go/quic-go/quicvarint"
)

const (
	opusLenMax       = 1275
	dtxLenMax        = 2
	silenceFrames    = 5
	audioPause       = 200 * time.Millisecond
	audioLevelVoice  = 0x80
	audioLevelMute   = 127
	audioLevelNormal = 20

	keyframeStreamsMax   = 4
	keyframeWriteTimeout = 5 * time.Second

	historyMin = 1024
	historyMax = 1 << 14

	reportActive = 5 * time.Second
	anchorWindow = 200 * time.Millisecond
)

var opusSilence = []byte{0xF8, 0xFF, 0xFE}

var (
	// ErrUnknownSource is returned for an SSRC that is not a local source of the right kind.
	ErrUnknownSource = errors.New("media: unknown source")
	// ErrKeyframeNeeded is returned for a delta frame that the receivers could not decode.
	ErrKeyframeNeeded = errors.New("media: the stream needs a keyframe")
	// ErrCongested is returned for a frame that was dropped because the connection is too slow.
	// A video stream continues with a keyframe.
	ErrCongested = errors.New("media: the connection is congested")
	// ErrInvalidFrame is returned for a frame that is not valid for its codec.
	ErrInvalidFrame = errors.New("media: invalid frame")
)

// source is a local stream.
type source struct {
	Source

	mu        sync.Mutex
	sequence  int64
	timestamp uint32
	started   bool
	stepped   time.Time

	previous []byte
	tail     int
	tailAt   time.Time
	paused   bool

	clock     time.Time // capture time of timestamp zero
	codec     Codec
	flowing   bool
	frame     uint16
	frameRate float64
	repairs   uint16
	history   []sentVideo
	fec       fecEncoder
	fecNext   uint16
	asked     time.Time

	anchorAt  time.Time
	anchor    uint32
	packets   uint32
	octets    uint32
	lastSent  time.Time
	reportDue time.Time
}

type sentVideo struct {
	sequence int64
	at       time.Time
	packet   *rtpPacket
}

func newSource(s Source) *source {
	out := &source{Source: s, sequence: rand.Int64N(1 << 15), timestamp: rand.Uint32(), frameRate: 30}
	if s.Codec.Video() {
		out.resizeHistory()
	}
	return out
}

func (s *source) resizeHistory() {
	s.history = make([]sentVideo, min(max(s.MaxBitrate/8000, historyMin), historyMax))
}

// step moves the timestamp of an audio source to the next frame and reports whether the frame
// follows a pause.
func (s *source) step(now time.Time) bool {
	idle := now.Sub(s.stepped)
	resumed := !s.started || s.paused || idle > audioPause
	frames := 1
	if s.started && resumed {
		frames = max(int((idle+audioFrame/2)/audioFrame), 1)
	}
	s.timestamp += uint32(frames) * audioStep
	s.started, s.paused, s.stepped = true, false, now
	return resumed
}

// SendAudio sends one Opus frame of 20 ms. The timestamp continues over pauses.
func (p *Plane) SendAudio(ssrc uint32, opus []byte, meta AudioMeta) error {
	s := p.source(ssrc)
	if s == nil || s.Codec.Video() {
		return ErrUnknownSource
	}
	if len(opus) == 0 || len(opus) > opusLenMax {
		return ErrInvalidFrame
	}
	level := meta.Level
	if level == 0 {
		level = audioLevelNormal
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tail = 0
	return p.sendAudio(s, opus, min(level, audioLevelMute)|audioLevelVoice, time.Now())
}

// EndAudio sends the silence frames that end a stretch of speech.
func (p *Plane) EndAudio(ssrc uint32) error {
	s := p.source(ssrc)
	if s == nil || s.Codec.Video() {
		return ErrUnknownSource
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started || s.paused || s.tail > 0 {
		return nil
	}
	s.tail, s.tailAt = silenceFrames, time.Now()
	p.signal()
	return nil
}

func (p *Plane) sendTail(s *source, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.tail > 0 && !now.Before(s.tailAt) {
		s.tail--
		s.tailAt = s.tailAt.Add(audioFrame)
		_ = p.sendAudio(s, opusSilence, audioLevelMute, now)
		s.paused = s.tail == 0
	}
}

func (p *Plane) sendAudio(s *source, opus []byte, level byte, now time.Time) error {
	resumed := s.step(now)
	if resumed || len(opus) <= dtxLenMax {
		s.previous = nil
	}
	if len(opus) <= dtxLenMax {
		return nil
	}
	params, ok := p.parameters(Opus)
	if !ok {
		return fmt.Errorf("media: no payload type for %s", Opus)
	}
	sealed, err := p.seal(Opus, opus)
	if err != nil {
		s.previous = nil
		return err
	}
	packet := &rtpPacket{
		payloadType: payloadRED, marker: resumed, sequence: uint16(s.sequence), timestamp: s.timestamp, ssrc: s.SSRC,
		extensions: []extension{{extAudioLevel, []byte{level}}, {extTransportCC, make([]byte, 2)}},
	}
	previous := s.previous
	room := int(p.t.datagramMax.Load()) - 1 - rtpHeaderLen - extensionsLen(packet.extensions)
	if len(previous) > redBlockLenMax || redLen(sealed, previous) > room {
		previous = nil
	}
	if redLen(sealed, previous) > room {
		s.previous = nil
		return ErrInvalidFrame
	}
	packet.payload = appendRED(make([]byte, 0, redLen(sealed, previous)), params.PayloadType, sealed, previous)
	s.sequence++
	s.previous = bytes.Clone(sealed)
	p.up.sendRealtime(newOutgoing(kindRTP, packet))
	s.sent(s.timestamp, now.Add(-audioFrame), now, 1, len(packet.payload))
	return nil
}

// sent records what the sender reports need. The anchor is the frame with the least delay in the
// last anchorWindow, so that neither bursts nor a slow caller shift the clock.
func (s *source) sent(timestamp uint32, captured, now time.Time, packets, octets int) {
	s.packets += uint32(packets)
	s.octets += uint32(octets)
	s.lastSent = now
	if s.reportDue.IsZero() {
		s.reportDue = now.Add(500 * time.Millisecond)
	}
	if s.anchorAt.IsZero() || captured.Sub(s.anchorAt) > anchorWindow || after(timestamp, s.rtpAt(captured)) {
		s.anchor, s.anchorAt = timestamp, captured
	}
}

func (s *source) clockRate() int64 {
	if s.Codec.Video() {
		return videoClock
	}
	return audioClock
}

func (s *source) rtpAt(t time.Time) uint32 {
	return s.anchor + uint32(int64(t.Sub(s.anchorAt))*(s.clockRate()/1000)/int64(time.Millisecond))
}

// report returns a sender report when one is due.
func (s *source) report(now, wall time.Time) *rtcp.SenderReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reportDue.IsZero() || now.Before(s.reportDue) {
		return nil
	}
	if now.Sub(s.lastSent) > reportActive {
		s.reportDue, s.anchorAt = time.Time{}, time.Time{}
		return nil
	}
	s.reportDue = now.Add(500*time.Millisecond + rand.N(time.Second))
	return &rtcp.SenderReport{
		SSRC: s.SSRC, NTPTime: toNTP(wall), RTPTime: s.rtpAt(now), PacketCount: s.packets, OctetCount: s.octets,
	}
}

// SendVideo sends one access unit: Annex B for H.264 and H.265, a temporal unit of OBUs for AV1,
// a frame for VP8 and VP9.
func (p *Plane) SendVideo(ssrc uint32, accessUnit []byte, meta VideoMeta) error {
	s := p.source(ssrc)
	if s == nil || !s.Codec.Video() {
		return ErrUnknownSource
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := isKeyframe(s.Codec, accessUnit)
	if !key && (!s.flowing || s.codec != s.Codec) {
		p.askKeyframe(s)
		return ErrKeyframeNeeded
	}
	if err := p.sendVideo(s, accessUnit, key, meta); err != nil {
		s.flowing = false
		p.askKeyframe(s)
		return err
	}
	s.flowing, s.codec = true, s.Codec
	return nil
}

func (p *Plane) sendVideo(s *source, accessUnit []byte, key bool, meta VideoMeta) error {
	params, ok := p.parameters(s.Codec)
	if !ok {
		return fmt.Errorf("media: no payload type for %s", s.Codec)
	}
	sealed, err := p.seal(s.Codec, accessUnit)
	if err != nil {
		return err
	}
	now := time.Now()
	captured := meta.Captured
	if captured.IsZero() {
		captured = now
	}
	timestamp := s.videoTimestamp(captured)
	exts := func(first, last bool) (out []extension) {
		if s.Codec == AV1 {
			out = append(out, extension{extDependency, dependencyDescriptor(s.frame, key, first, last)})
		}
		if s.RID != "" {
			out = append(out, extension{extRID, []byte(s.RID)})
		}
		return out
	}
	payloads, err := packetize(s.Codec, accessUnit, sealed, p.payloadMax(exts(true, true)))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidFrame, err)
	}
	packets := make([]*rtpPacket, len(payloads))
	octets := 0
	for i, payload := range payloads {
		packets[i] = &rtpPacket{
			payloadType: params.PayloadType, marker: i == len(payloads)-1, sequence: uint16(s.sequence + int64(i)),
			timestamp: timestamp, ssrc: s.SSRC, extensions: exts(i == 0, i == len(payloads)-1), payload: payload,
		}
		octets += len(payload)
	}
	if key {
		s.fec.reset()
		err = p.sendKeyframe(s, packets)
	} else {
		err = p.sendDelta(s, packets)
	}
	if err != nil {
		return err
	}
	for i, packet := range packets {
		x := s.sequence + int64(i)
		s.history[x%int64(len(s.history))] = sentVideo{x, now, packet}
	}
	s.sequence += int64(len(packets))
	s.frame++
	s.sent(timestamp, captured, now, len(packets), octets)
	return nil
}

func (s *source) videoTimestamp(captured time.Time) uint32 {
	if s.clock.IsZero() {
		s.clock = captured
		s.timestamp, s.started = rand.Uint32(), true
		s.stepped = captured
		return s.timestamp
	}
	ticks := int64(captured.Sub(s.stepped)) * videoClock / int64(time.Second)
	if ticks < 1 {
		ticks = 1
	}
	if ticks < videoClock {
		s.frameRate = 0.9*s.frameRate + 0.1*videoClock/float64(ticks)
	}
	s.timestamp += uint32(ticks)
	s.stepped = s.stepped.Add(time.Duration(ticks * int64(time.Second) / videoClock))
	return s.timestamp
}

// payloadMax leaves room for the retransmission of a packet and for its parity.
func (p *Plane) payloadMax(exts []extension) int {
	limit := int(p.t.datagramMax.Load()) - 1 - rtpHeaderLen
	cc := extension{extTransportCC, make([]byte, 2)}
	protected := 0
	for _, e := range exts {
		protected += 1 + len(e.value)
	}
	return min(
		limit-extensionsLen(append(exts, cc))-2,
		limit-extensionsLen([]extension{cc})-fecHeaderLen-1-protected,
	)
}

func (p *Plane) sendDelta(s *source, packets []*rtpPacket) error {
	params := p.up.fecParams(s.frameRate)
	out := make([]outgoing, 0, len(packets))
	cc := extension{extTransportCC, make([]byte, 2)}
	for _, packet := range packets {
		wire := *packet
		wire.extensions = append(packet.extensions[:len(packet.extensions):len(packet.extensions)], cc)
		out = append(out, newOutgoing(kindRTP, &wire))
		if p.t.caps&capVideoFEC == 0 {
			continue
		}
		for _, parity := range s.fec.push(packet, params) {
			out = append(out, newOutgoing(kindFEC, &rtpPacket{
				payloadType: payloadFEC, sequence: s.fecNext, timestamp: packet.timestamp, ssrc: s.SSRC,
				extensions: []extension{cc}, payload: parity.marshal(),
			}))
			s.fecNext++
		}
	}
	if !p.up.sendPaced(out) {
		return ErrCongested
	}
	return nil
}

// sendKeyframe writes a keyframe to a stream of its own.
func (p *Plane) sendKeyframe(s *source, packets []*rtpPacket) error {
	select {
	case p.keyframeSlots <- struct{}{}:
	default:
		return ErrCongested
	}
	b := binary.BigEndian.AppendUint32([]byte{streamKeyframe}, s.SSRC)
	b = quicvarint.Append(b, uint64(packets[0].timestamp))
	for _, packet := range packets {
		b = quicvarint.Append(b, uint64(rtpHeaderLen+extensionsLen(packet.extensions)+len(packet.payload)))
		b = appendRTP(b, packet)
	}
	if !p.spawn(func() {
		defer func() { <-p.keyframeSlots }()
		if err := p.writeKeyframe(b); err != nil {
			s.mu.Lock()
			s.flowing = false
			p.askKeyframe(s)
			s.mu.Unlock()
		}
	}) {
		<-p.keyframeSlots
		return ErrClosed
	}
	return nil
}

func (p *Plane) writeKeyframe(b []byte) error {
	ctx, cancel := context.WithTimeout(p.ctx, keyframeWriteTimeout)
	defer cancel()
	stream, err := p.t.conn.OpenUniStreamSync(ctx)
	if err != nil {
		return err
	}
	stream.SetPriority(4, false)
	stop := context.AfterFunc(ctx, func() { stream.CancelWrite(0) })
	defer stop()
	if _, err = stream.Write(b); err != nil {
		return err
	}
	return stream.Close()
}

// askKeyframe reports a keyframe request of s at most every keyframeInterval.
func (p *Plane) askKeyframe(s *source) {
	if now := time.Now(); now.Sub(s.asked) >= keyframeInterval {
		s.asked = now
		if p.cfg.OnKeyframeRequest != nil {
			p.deliver.push(event{call: func() { p.cfg.OnKeyframeRequest(s.SSRC) }})
		}
	}
}

// repair retransmits a packet that is still in the history.
func (p *Plane) repair(s *source, sequence uint16, now time.Time, age time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	newest := s.sequence - 1
	x := newest - int64(uint16(newest)-sequence)
	if s.RTXSSRC == 0 || x < 0 || len(s.history) == 0 {
		return
	}
	sent := s.history[x%int64(len(s.history))]
	if sent.packet == nil || sent.sequence != x || now.Sub(sent.at) > age {
		return
	}
	payloadType, ok := p.rtxFor(sent.packet.payloadType)
	if !ok {
		return
	}
	rtx := *sent.packet
	rtx.payloadType, rtx.sequence, rtx.ssrc = payloadType, s.repairs, s.RTXSSRC
	rtx.extensions = nil
	for _, e := range sent.packet.extensions {
		if e.id == extRID {
			e.id = extRepairedRID
		}
		rtx.extensions = append(rtx.extensions, e)
	}
	rtx.extensions = append(rtx.extensions, extension{extTransportCC, make([]byte, 2)})
	rtx.payload = append(binary.BigEndian.AppendUint16(nil, sequence), sent.packet.payload...)
	if p.up.sendRepair(newOutgoing(kindRTX, &rtx)) {
		s.repairs++
	}
}
