package fluxervoice

import (
	"context"
	crand "crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/invaliduser231/fluxer-go/voice/internal/media"
)

const (
	resumeWindow  = 60 * time.Second
	resumeWaitMax = 5 * time.Second
	mediaTimeout  = 20 * time.Second
)

// ErrClosed is returned after the connection has ended.
var ErrClosed = errors.New("voice: connection closed")

type outgoing struct {
	op     int
	d      any
	binary []byte
}

// Conn is a connection to the Fluxer voice server.
type Conn struct {
	cfg    Config
	events Events
	log    *slog.Logger
	ctx    context.Context
	cancel context.CancelFunc

	established chan struct{}
	done        chan struct{}
	err         error

	codecs []codecOffer
	params []media.CodecParameters
	group  *group
	roster *roster
	early  chan earlyResult
	bind   [32]byte

	mu        sync.Mutex
	sock      *socket
	outbox    []outgoing
	open      bool
	seq       int
	lastAck   time.Time
	ready     readyPayload
	transport *media.Transport
	plane     *media.Plane
	encrypted bool
	sending   sending
	wants     map[uint32]int
}

type earlyResult struct {
	t   *media.Transport
	err error
}

// Dial connects with a grant and returns once media can flow.
func Dial(ctx context.Context, cfg Config) (*Conn, error) {
	if cfg.Events == nil {
		cfg.Events = NopEvents{}
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	c := &Conn{
		cfg: cfg, events: cfg.Events, log: cfg.Logger, seq: -1, wants: map[uint32]int{},
		established: make(chan struct{}), done: make(chan struct{}),
	}
	c.codecs, c.params = offers(cfg.Codecs)
	c.roster = newRoster(c)
	c.group = newGroup(c)
	c.ctx, c.cancel = context.WithCancel(context.WithoutCancel(ctx))
	c.dialEarly()
	go c.run()
	select {
	case <-c.established:
		return c, nil
	case <-c.done:
		return nil, c.err
	case <-ctx.Done():
		c.cancel()
		<-c.done
		return nil, ctx.Err()
	}
}

// Done is closed when the connection has ended.
func (c *Conn) Done() <-chan struct{} { return c.done }

// Close leaves the room and waits until the connection has ended.
func (c *Conn) Close() {
	c.cancel()
	<-c.done
}

func (c *Conn) run() {
	err := c.serve(c.identify)
	for err != nil && c.ctx.Err() == nil && c.isEstablished() && resumable(err) {
		c.log.Warn("voice signalling dropped", "err", err)
		err = c.resume(err)
	}
	c.finish(err)
}

func (c *Conn) finish(err error) {
	closed := c.ctx.Err() != nil
	c.cancel()
	c.mu.Lock()
	t, p := c.transport, c.plane
	c.transport, c.plane = nil, nil
	c.mu.Unlock()
	if p != nil {
		_ = p.Close()
	}
	if t != nil {
		_ = t.Close(media.CloseLeave, "")
	}
	switch {
	case closed:
		err = nil
	case err == nil:
		err = ErrClosed
	}
	c.err = err
	if c.err == nil && !c.isEstablished() {
		c.err = ErrClosed
	}
	close(c.done)
	if c.isEstablished() {
		c.events.Closed(err)
	}
}

func (c *Conn) isEstablished() bool {
	select {
	case <-c.established:
		return true
	default:
		return false
	}
}

// serve runs one socket from its first frame to its end.
func (c *Conn) serve(first func(*socket) error) error {
	s, err := openSocket(c.ctx, c.cfg.Endpoint, c.cfg.HTTP)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(c.ctx, func() { s.close(1000, "") })
	defer stop()
	defer func() {
		c.mu.Lock()
		if c.sock == s {
			c.sock = nil
		}
		c.mu.Unlock()
		s.drop()
	}()
	if err := first(s); err != nil {
		return err
	}
	for {
		f, err := s.read()
		if err != nil {
			return err
		}
		if err := c.handle(s, f); err != nil {
			return err
		}
	}
}

func (c *Conn) identify(s *socket) error {
	d := map[string]any{
		"server_id": c.cfg.ServerID, "channel_id": c.cfg.ChannelID, "user_id": c.cfg.UserID,
		"session_id": c.cfg.ConnectionID, "token": c.cfg.Token,
		"video": len(c.cfg.Layers) > 0, "max_dave_protocol_version": daveVersion,
		"features": []string{featureSource},
	}
	if len(c.cfg.Layers) > 0 {
		d["streams"] = c.cfg.Layers
	}
	if hasClaim(c.cfg.Token, "qos") {
		d["qos_limits"] = qosVersion
	}
	if c.early != nil {
		d["early_media"] = map[string]any{"v": 1, "binding": c.bind[:]}
	}
	c.attach(s)
	return s.send(opIdentify, d)
}

func (c *Conn) attach(s *socket) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sock = s
}

func (c *Conn) resume(cause error) error {
	c.mu.Lock()
	deadline := c.lastAck.Add(resumeWindow)
	c.mu.Unlock()
	wait := 250 * time.Millisecond
	for time.Now().Before(deadline) {
		resumed := false
		err := c.serve(func(s *socket) error {
			c.mu.Lock()
			seq := c.seq
			c.mu.Unlock()
			err := s.send(opResume, map[string]any{
				"server_id": c.cfg.ServerID, "channel_id": c.cfg.ChannelID, "session_id": c.cfg.ConnectionID,
				"token": c.cfg.Token, "seq_ack": seq,
			})
			if err != nil {
				return err
			}
			for {
				f, err := s.read()
				if err != nil {
					return err
				}
				if f.op == opResumed {
					resumed = true
					return c.resumed(s)
				}
				if err := c.handle(s, f); err != nil {
					return err
				}
			}
		})
		if resumed || c.ctx.Err() != nil || !resumable(err) {
			return err
		}
		cause = err
		t := time.NewTimer(wait/2 + rand.N(wait/2+1))
		select {
		case <-c.ctx.Done():
			t.Stop()
			return c.ctx.Err()
		case <-t.C:
		}
		wait = min(wait*2, resumeWaitMax)
	}
	return &CloseError{Code: 4006, Reason: "resume window passed: " + cause.Error()}
}

func (c *Conn) resumed(s *socket) error {
	c.mu.Lock()
	c.sock = s
	c.lastAck = time.Now()
	out := c.outbox
	c.outbox = nil
	c.mu.Unlock()
	for _, o := range out {
		if err := c.writeTo(s, o); err != nil {
			return err
		}
	}
	return c.restate(s)
}

func (c *Conn) writeTo(s *socket, o outgoing) error {
	if o.binary != nil {
		return s.sendBinary(byte(o.op), o.binary)
	}
	return s.send(o.op, o.d)
}

// send writes a frame, or keeps it while signalling is down or the session has not started. State
// that restate sends again anyway is passed with keep false.
func (c *Conn) send(o outgoing, keep bool) {
	c.mu.Lock()
	s := c.sock
	if s == nil || !c.open {
		if keep {
			c.outbox = append(c.outbox, o)
		}
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	if err := c.writeTo(s, o); err != nil {
		c.log.Debug("voice signalling write failed", "op", o.op, "err", err)
	}
}

// begin releases what was held back until Session Description.
func (c *Conn) begin() {
	c.mu.Lock()
	out := c.outbox
	c.open, c.outbox = true, nil
	c.mu.Unlock()
	for _, o := range out {
		c.send(o, true)
	}
}

func (c *Conn) lastSeq() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.seq
}

func (c *Conn) handle(s *socket, f frame) error {
	err := c.dispatch(s, f)
	if f.seq >= 0 {
		c.mu.Lock()
		c.seq = f.seq
		c.mu.Unlock()
	}
	return err
}

func (c *Conn) dispatch(s *socket, f frame) error {
	switch f.op {
	case opHello:
		var d struct {
			Interval int64 `json:"heartbeat_interval"`
		}
		if err := json.Unmarshal(f.d, &d); err != nil || d.Interval <= 0 {
			return errors.New("voice: bad hello")
		}
		c.mu.Lock()
		if c.lastAck.IsZero() {
			c.lastAck = time.Now()
		}
		c.mu.Unlock()
		s.beat(time.Duration(d.Interval)*time.Millisecond, c.lastSeq)
	case opHeartbeat:
		return s.heartbeat(c.lastSeq())
	case opHeartbeatACK:
		s.missed.Store(0)
		c.mu.Lock()
		c.lastAck = time.Now()
		c.mu.Unlock()
	case opReady:
		return c.onReady(s, f.d)
	case opSessionDescription:
		return c.onDescription(f.d)
	case opPrepareTransition:
		return &CloseError{Code: statusUnsupported, Reason: "voice server asked for unencrypted media"}
	default:
		c.dispatchRoom(f)
	}
	return nil
}

func (c *Conn) dispatchRoom(f frame) {
	var err error
	switch f.op {
	case opClientsConnect, opClientDisconnect, opSpeaking, opVideo, opClientPlatform:
		err = c.roster.handle(f)
	case opSessionUpdate:
		err = c.onSessionUpdate(f.d)
	case opSinkWants:
		err = c.onDemand(f.d)
	case opMediaLimits:
		err = c.onLimits(f.d)
	case opPrepareEpoch, opExecuteTransition, opExternalSender, opProposals, opAnnounceCommit, opWelcome:
		err = c.group.handle(f)
	}
	if err != nil {
		c.log.Warn("voice event failed", "op", f.op, "err", err)
	}
}

func (c *Conn) dialEarly() {
	e := c.cfg.Early
	if e == nil {
		return
	}
	_, _ = crand.Read(c.bind[:])
	c.early = make(chan earlyResult, 1)
	go func() {
		ctx, stop := context.WithTimeout(c.ctx, mediaTimeout)
		defer stop()
		t, err := media.Dial(ctx, media.TransportConfig{
			Host: e.Host, Port: e.Port, Auth: media.Auth{Mode: e.Mode, LeafSHA256: e.SHA256},
			Early: &media.Early{Binding: c.bind, Token: c.cfg.Token},
		})
		c.early <- earlyResult{t, err}
	}()
}

func (c *Conn) dialMedia(r readyPayload) (*media.Transport, error) {
	ctx, stop := context.WithTimeout(c.ctx, mediaTimeout)
	defer stop()
	cfg := r.transport()
	if c.early != nil {
		res := <-c.early
		if res.err == nil && c.cfg.Early.Host == cfg.ServerName && c.cfg.Early.Port == cfg.Port {
			return res.t, nil
		}
		if res.err == nil {
			_ = res.t.Close(media.CloseLeave, "")
		}
		c.log.Debug("early media transport not used", "err", res.err)
	}
	return media.Dial(ctx, cfg)
}

func (c *Conn) onReady(s *socket, d json.RawMessage) error {
	var r readyPayload
	if err := json.Unmarshal(d, &r); err != nil {
		return err
	}
	c.mu.Lock()
	c.ready = r
	c.mu.Unlock()
	go func() {
		t, err := c.dialMedia(r)
		if err != nil {
			_ = s.send(opNoRoute, map[string]any{})
			s.cancel(&MediaError{Err: err})
			return
		}
		c.mu.Lock()
		c.transport = t
		c.mu.Unlock()
		if c.ctx.Err() != nil {
			_ = t.Close(media.CloseLeave, "")
			return
		}
		context.AfterFunc(c.ctx, func() { _ = t.Close(media.CloseLeave, "") })
		_ = s.send(opSelectProtocol, map[string]any{
			"protocol": "quic", "codecs": c.codecs,
			"data": map[string]any{"address": r.IP, "port": r.Port, "mode": transportMode},
		})
		<-t.Done()
		c.mediaLost(t.Err())
	}()
	return nil
}

// MediaError reports that the media transport could not be opened or ended.
type MediaError struct{ Err error }

// Error describes the failure.
func (e *MediaError) Error() string { return "voice: media transport: " + e.Err.Error() }

// Unwrap returns the transport error.
func (e *MediaError) Unwrap() error { return e.Err }

func (c *Conn) mediaLost(err error) {
	if c.ctx.Err() != nil {
		return
	}
	if err == nil {
		err = errors.New("closed")
	}
	c.mu.Lock()
	s := c.sock
	c.mu.Unlock()
	if s != nil {
		s.cancel(&MediaError{Err: err})
	}
}

func (c *Conn) onDescription(d json.RawMessage) error {
	var desc descriptionPayload
	if err := json.Unmarshal(d, &desc); err != nil {
		return err
	}
	c.begin()
	switch desc.DAVEVersion {
	case daveVersion:
		if err := c.group.start(desc.MediaSessionID); err != nil {
			return err
		}
	case 0:
	default:
		return &CloseError{Code: statusUnsupported, Reason: "unsupported encryption version"}
	}
	cfg := media.PlaneConfig{
		SSRC: c.SSRC(), Codecs: c.params, Logger: c.log,
		OnFrame: c.events.Frame, OnKeyframeRequest: c.events.KeyframeRequest, OnStats: c.events.Stats,
	}
	if desc.DAVEVersion != 0 {
		cfg.Sealer, cfg.Opener = c.group, c.group
	}
	c.mu.Lock()
	c.encrypted = desc.DAVEVersion != 0
	c.plane = media.NewPlane(c.transport, cfg)
	err := c.plane.AddSource(media.Source{SSRC: c.ready.SSRC, Codec: media.Opus})
	c.mu.Unlock()
	if err != nil {
		return err
	}
	c.setCodec(desc.VideoCodec)
	close(c.established)
	return nil
}
