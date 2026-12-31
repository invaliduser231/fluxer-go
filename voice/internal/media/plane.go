package media

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

const (
	audioWaitDefault = 60 * time.Millisecond

	inboundMax   = 1024
	tickBusy     = 10 * time.Millisecond
	tickIdle     = 250 * time.Millisecond
	busyFor      = time.Second
	feedbackTick = 50 * time.Millisecond
	reportTick   = time.Second
	statsTick    = time.Second
	adviceMax    = 5 * time.Second
)

// ErrClosed is returned after the plane has ended.
var ErrClosed = errors.New("media: plane closed")

// PlaneConfig configures a Plane. The callbacks run one at a time and must not block, because
// frames are dropped while they do. They may call the methods of the plane except Close.
type PlaneConfig struct {
	// SSRC is the audio SSRC of Ready, which identifies this side in all feedback. It is the
	// first audio source when zero.
	SSRC uint32
	// Sealer is nil when frames are not encrypted.
	Sealer Sealer
	// Opener is nil when frames are not encrypted.
	Opener Opener
	Codecs []CodecParameters
	Logger *slog.Logger
	// MaxAudioWait bounds how long an audio gap holds back later frames, 60 ms when zero.
	MaxAudioWait time.Duration
	// MaxVideoWait bounds how long a video gap is repaired before the stream waits for a
	// keyframe. Zero picks 200 ms to 1 s from the round trip time.
	MaxVideoWait time.Duration
	// OnFrame receives the frames of all remotes.
	OnFrame func(ssrc uint32, frame Frame)
	// OnKeyframeRequest reports that a local video source has to send a keyframe.
	OnKeyframeRequest func(ssrc uint32)
	// OnStats receives a snapshot every second.
	OnStats func(Stats)
}

// Stats is a snapshot of the state of a Plane. The counters start with the plane.
type Stats struct {
	// SendBitrate is the estimated uplink capacity in bits per second, zero while unknown.
	SendBitrate int
	RTT         time.Duration
	// Loss is the recent share of sent packets the server reported missing, 0 to 1.
	Loss            float64
	PacketsSent     uint64
	PacketsLost     uint64
	PacketsDropped  uint64
	PacketsReceived uint64
	// PacketsRecovered counts lost packets that were rebuilt from the parity of others.
	PacketsRecovered uint64
	FramesReceived   uint64
	// FramesOverflowed counts received frames dropped because the callbacks were too slow.
	FramesOverflowed uint64
	Undecryptable    uint64
	Malformed        uint64
	Unrouted         uint64
	// ViewerBitrate is the bitrate the viewers of a local video source can take, by SSRC. A
	// source without a recent limit is absent.
	ViewerBitrate map[uint32]int
}

type counters struct {
	received, recovered, frames, overflow, undecryptable, malformed, unrouted atomic.Uint64
}

type advice struct {
	bps int
	at  time.Time
}

// Source is a local stream assigned by Ready.
type Source struct {
	SSRC    uint32
	RTXSSRC uint32
	Codec   Codec
	RID     string
	// MaxBitrate is the granted bitrate. It only sizes the retransmission history.
	MaxBitrate int
}

// Remote is a stream of another connection, learned from Speaking or Video.
type Remote struct {
	SSRC    uint32
	RTXSSRC uint32
	Video   bool
}

// AudioMeta describes an outgoing audio frame.
type AudioMeta struct {
	// Level is the level in dB below full scale, 1 to 127. Zero means unknown.
	Level uint8
}

// VideoMeta describes an outgoing access unit.
type VideoMeta struct {
	// Captured is the capture time, the time of the call when zero.
	Captured time.Time
}

type remote struct {
	Remote
	reception reception
	audio     audioReceiver
	video     *videoReceiver
	gone      atomic.Bool
	broken    bool // only for the deliverer
}

type inbound struct {
	datagram []byte
	at       time.Time
}

// Plane owns the RTP state of one transport.
type Plane struct {
	t             *Transport
	cfg           PlaneConfig
	log           *slog.Logger
	epoch         time.Time
	up            *uplink
	deliver       *deliverer
	counters      counters
	keyframeSlots chan struct{}
	in            chan inbound
	wake          chan struct{}
	ctx           context.Context
	cancel        context.CancelFunc

	wgMu   sync.Mutex
	wg     sync.WaitGroup
	closed bool

	mu       sync.Mutex
	ssrc     uint32
	codecs   map[Codec]CodecParameters
	types    map[uint8]Codec
	rtxTypes map[uint8]uint8 // media payload type by RTX payload type
	sources  map[uint32]*source
	remotes  map[uint32]*remote
	repairs  map[uint32]*remote
	advice   map[uint32]advice
	arrivals arrivals
	rtt      time.Duration

	activeAt   time.Time
	feedbackAt time.Time
	reportAt   time.Time
	statsAt    time.Time
}

// NewPlane starts the RTP streams on a transport. It ends with the transport.
func NewPlane(t *Transport, cfg PlaneConfig) *Plane {
	if cfg.MaxAudioWait == 0 {
		cfg.MaxAudioWait = audioWaitDefault
	}
	now := time.Now()
	p := &Plane{
		t: t, cfg: cfg, ssrc: cfg.SSRC, log: cfg.Logger, epoch: now, up: newUplink(t, now),
		keyframeSlots: make(chan struct{}, keyframeStreamsMax), in: make(chan inbound, inboundMax), wake: make(chan struct{}, 1),
		codecs: make(map[Codec]CodecParameters), types: make(map[uint8]Codec), rtxTypes: make(map[uint8]uint8),
		sources: make(map[uint32]*source), remotes: make(map[uint32]*remote), repairs: make(map[uint32]*remote),
		advice:   make(map[uint32]advice),
		reportAt: now, statsAt: now,
	}
	p.ctx, p.cancel = context.WithCancel(t.conn.Context())
	p.deliver = &deliverer{p: p, wake: make(chan struct{}, 1)}
	p.SetCodecs(cfg.Codecs)
	p.spawn(p.readDatagrams)
	p.spawn(p.acceptKeyframes)
	p.spawn(p.loop)
	p.spawn(func() { p.up.run(p.ctx.Done()) })
	p.spawn(p.deliver.run)
	return p
}

func (p *Plane) spawn(f func()) bool {
	p.wgMu.Lock()
	defer p.wgMu.Unlock()
	if p.closed {
		return false
	}
	p.wg.Go(f)
	return true
}

func (p *Plane) signal() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Close stops the plane and waits for its goroutines. It does not close the transport.
func (p *Plane) Close() error {
	p.wgMu.Lock()
	p.closed = true
	p.wgMu.Unlock()
	p.cancel()
	p.wg.Wait()
	return nil
}

// SetCodecs replaces the payload types this side offered. Packets with the payload types from
// before are still understood.
func (p *Plane) SetCodecs(codecs []CodecParameters) {
	p.mu.Lock()
	defer p.mu.Unlock()
	clear(p.codecs)
	for _, c := range codecs {
		p.codecs[c.Codec] = c
		p.types[c.PayloadType] = c.Codec
		if c.RTXPayloadType != 0 {
			p.rtxTypes[c.RTXPayloadType] = c.PayloadType
		}
	}
}

func (p *Plane) parameters(c Codec) (CodecParameters, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	params, ok := p.codecs[c]
	return params, ok
}

func (p *Plane) rtxFor(payloadType uint8) (uint8, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for rtx, media := range p.rtxTypes {
		if media == payloadType {
			return rtx, true
		}
	}
	return 0, false
}

// AddSource registers a local stream. For a known one it updates the codec and the bitrate, and
// a new codec starts with a keyframe.
func (p *Plane) AddSource(s Source) error {
	if s.SSRC == 0 || s.Codec == 0 || s.Codec.Video() && s.RTXSSRC == s.SSRC || len(s.RID) > 8 {
		return errors.New("media: invalid source")
	}
	p.mu.Lock()
	known := p.sources[s.SSRC]
	if known == nil {
		p.sources[s.SSRC] = newSource(s)
	}
	if p.ssrc == 0 && s.Codec == Opus {
		p.ssrc = s.SSRC
	}
	p.mu.Unlock()
	if known == nil {
		return nil
	}
	known.mu.Lock()
	defer known.mu.Unlock()
	if known.Codec.Video() != s.Codec.Video() {
		return errors.New("media: a source cannot change between audio and video")
	}
	resize := s.MaxBitrate > known.MaxBitrate && s.Codec.Video()
	known.Source = s
	if resize {
		known.resizeHistory()
	}
	return nil
}

// RemoveSource forgets a local stream.
func (p *Plane) RemoveSource(ssrc uint32) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.sources, ssrc)
	delete(p.advice, ssrc)
}

func (p *Plane) source(ssrc uint32) *source {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sources[ssrc]
}

func (p *Plane) allSources() []*source {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]*source, 0, len(p.sources))
	for _, s := range p.sources {
		out = append(out, s)
	}
	return out
}

// AddRemote starts receiving a stream. A stream that is already known keeps its state.
func (p *Plane) AddRemote(r Remote) error {
	if r.SSRC == 0 || r.Video && r.RTXSSRC == r.SSRC {
		return errors.New("media: invalid remote")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if old := p.remotes[r.SSRC]; old != nil {
		if old.Remote == r {
			return nil
		}
		p.removeRemote(r.SSRC)
	}
	n := &remote{Remote: r, reception: reception{clock: audioClock}}
	if r.Video {
		n.reception.clock = videoClock
		n.video = newVideoReceiver()
	}
	p.remotes[r.SSRC] = n
	if r.Video && r.RTXSSRC != 0 {
		p.repairs[r.RTXSSRC] = n
	}
	return nil
}

// RemoveRemote stops receiving a stream.
func (p *Plane) RemoveRemote(ssrc uint32) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.removeRemote(ssrc)
}

func (p *Plane) removeRemote(ssrc uint32) {
	if r := p.remotes[ssrc]; r != nil {
		r.gone.Store(true)
		delete(p.repairs, r.RTXSSRC)
		delete(p.remotes, ssrc)
	}
}

// RequestKeyframe asks the sender of a remote video stream for a keyframe. Requests closer
// together than 500 ms are joined.
func (p *Plane) RequestKeyframe(ssrc uint32) {
	p.mu.Lock()
	if r := p.remotes[ssrc]; r != nil && r.video != nil {
		r.video.wanted = true
	}
	p.mu.Unlock()
	p.signal()
}

func (p *Plane) seal(codec Codec, frame []byte) ([]byte, error) {
	if p.ctx.Err() != nil {
		return nil, ErrClosed
	}
	if p.cfg.Sealer == nil {
		return frame, nil
	}
	return p.cfg.Sealer.Seal(codec, frame)
}

// Stats returns the current snapshot.
func (p *Plane) Stats() Stats {
	s := p.up.stats()
	c := &p.counters
	s.PacketsReceived, s.PacketsRecovered, s.FramesReceived = c.received.Load(), c.recovered.Load(), c.frames.Load()
	s.FramesOverflowed, s.Undecryptable = c.overflow.Load(), c.undecryptable.Load()
	s.Malformed, s.Unrouted = c.malformed.Load(), c.unrouted.Load()
	p.mu.Lock()
	defer p.mu.Unlock()
	for ssrc, a := range p.advice {
		if time.Since(a.at) < adviceMax {
			if s.ViewerBitrate == nil {
				s.ViewerBitrate = make(map[uint32]int)
			}
			s.ViewerBitrate[ssrc] = a.bps
		}
	}
	return s
}
