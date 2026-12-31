package voice

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/invaliduser231/fluxer-go"
)

const streamPings = 5

// StreamGateway sends the Go Live commands. *fluxer.Session implements it.
type StreamGateway interface {
	CreateStream(ctx context.Context, guildID, channelID string) error
	DeleteStream(ctx context.Context, key fluxer.StreamKey) error
	WatchStream(ctx context.Context, key fluxer.StreamKey) error
	PingStream(ctx context.Context, key fluxer.StreamKey) error
	SetStreamPaused(ctx context.Context, key fluxer.StreamKey, paused bool) error
}

// StreamError tells why Fluxer refused or ended a stream, with one of the fluxer.StreamEnd reasons.
type StreamError struct{ Reason string }

// Error returns the reason.
func (e *StreamError) Error() string { return "voice: stream ended: " + e.Reason }

type streamEvent struct {
	grant *fluxer.StreamServerUpdate
	err   error
}

// Stream is a screen share the bot sends or watches.
type Stream struct {
	Key fluxer.StreamKey

	c    *Conn
	opts Options
	send *VideoOptions
	done chan struct{}
	once sync.Once

	mu    sync.Mutex
	room  Room
	video VideoWriter
	audio AudioWriter
	err   error
	gen   int
	pings int
}

// StartStream shares a screen in the channel. The stream has a video and an audio part, see
// Stream.WriteFrame and Stream.WriteOpus. It needs the permission to stream.
func (c *Conn) StartStream(ctx context.Context, opts VideoOptions) (*Stream, error) {
	room := c.Room()
	if room == nil {
		return nil, ErrClosed
	}
	key := fluxer.StreamKey{GuildID: c.guildID, ChannelID: c.ChannelID(), OwnerID: c.m.userID("")}
	s := &Stream{Key: key, c: c, send: &opts, done: make(chan struct{})}
	if !c.onFluxerVoice() {
		s.room = room
		if err := s.start(); err != nil {
			return nil, err
		}
		return s, c.update(ctx, func() { c.selfStream = true })
	}
	s.opts = Options{Logger: c.opts.Logger, IdentityKey: c.opts.IdentityKey, screen: true}
	return s, s.open(ctx, func(gw StreamGateway) error { return gw.CreateStream(ctx, key.GuildID, key.ChannelID) })
}

// WatchStream receives the screen share of another member of the call. Its picture and sound arrive
// through Options.OnTrack as Screen and ScreenAudio. Calls on LiveKit need no WatchStream: with
// Options.ReceiveVideo they deliver screen shares like any other track.
func (c *Conn) WatchStream(ctx context.Context, ownerID string) (*Stream, error) {
	if !c.onFluxerVoice() {
		return nil, ErrUnsupported
	}
	key := fluxer.StreamKey{GuildID: c.guildID, ChannelID: c.ChannelID(), OwnerID: ownerID}
	s := &Stream{Key: key, c: c, done: make(chan struct{})}
	s.opts = Options{
		Logger: c.opts.Logger, IdentityKey: c.opts.IdentityKey, OnTrack: c.opts.OnTrack, ReceiveVideo: true, screen: true,
	}
	return s, s.open(ctx, func(gw StreamGateway) error { return gw.WatchStream(ctx, key) })
}

func (s *Stream) open(ctx context.Context, ask func(StreamGateway) error) error {
	gw, ok := s.c.m.Gateway.(StreamGateway)
	if !ok {
		return ErrUnsupported
	}
	m, key := s.c.m, s.Key.String()
	wait := make(chan streamEvent, 1)
	m.mu.Lock()
	if m.live[key] != nil || m.streams[key] != nil {
		m.mu.Unlock()
		return ErrBusy
	}
	m.streams[key] = wait
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.streams, key)
		m.mu.Unlock()
	}()
	if err := ask(gw); err != nil {
		return err
	}
	timer := time.NewTimer(cmp.Or(m.Timeout, 10*time.Second))
	defer timer.Stop()
	var e streamEvent
	select {
	case e = <-wait:
	case <-timer.C:
		return ErrTimeout
	case <-ctx.Done():
		return ctx.Err()
	}
	if e.err != nil {
		return e.err
	}
	m.mu.Lock()
	m.live[key] = s
	m.mu.Unlock()
	if err := s.connect(ctx, e.grant); err != nil {
		s.end(err)
		return errors.Join(err, gw.DeleteStream(context.WithoutCancel(ctx), s.Key))
	}
	return nil
}

func (s *Stream) connect(ctx context.Context, e *fluxer.StreamServerUpdate) error {
	s.mu.Lock()
	s.gen++
	gen := s.gen
	s.mu.Unlock()
	g := Grant{StreamKey: e.StreamKey, UserID: s.c.m.userID(e.Token), VoiceServerUpdate: fluxer.VoiceServerUpdate{
		Token: e.Token, Endpoint: e.Endpoint, GuildID: s.Key.GuildID, ChannelID: s.Key.ChannelID,
		ConnectionID: s.c.ConnectionID(), FluxerVoice: true,
	}}
	room, err := s.c.m.connector()(ctx, g, s.opts, func(err error, retry bool) { go s.dropped(gen, err, retry) })
	if err != nil {
		return err
	}
	s.mu.Lock()
	old := s.room
	s.room, s.pings = room, 0
	s.mu.Unlock()
	if old != nil {
		old.Close()
	}
	return s.start()
}

func (s *Stream) start() error {
	if s.send == nil {
		return nil
	}
	s.mu.Lock()
	room := s.room
	s.mu.Unlock()
	video, err := room.Video(Screen, *s.send)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.video, s.audio = video, nil
	s.mu.Unlock()
	if s.send.OnKeyframeRequest != nil {
		s.send.OnKeyframeRequest()
	}
	return nil
}

func (s *Stream) dropped(gen int, err error, retry bool) {
	s.mu.Lock()
	current := s.gen == gen
	s.pings++
	tries := s.pings
	s.mu.Unlock()
	gw, ok := s.c.m.Gateway.(StreamGateway)
	if !current || s.isDone() {
		return
	}
	if !retry || !ok || tries > streamPings || s.c.isClosed() {
		s.end(err)
		return
	}
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	_ = pause(ctx, time.Duration(tries)*time.Second)
	if err := gw.PingStream(ctx, s.Key); err != nil {
		s.dropped(gen, err, true)
	}
}

func (s *Stream) regrant(e *fluxer.StreamServerUpdate) {
	if e.Endpoint == "" {
		s.mu.Lock()
		gen := s.gen
		s.mu.Unlock()
		s.dropped(gen, errors.New("voice: voice server is gone"), true)
		return
	}
	ctx, stop := context.WithTimeout(context.Background(), 30*time.Second)
	defer stop()
	if err := s.connect(ctx, e); err != nil {
		s.end(err)
	}
}

// WriteFrame sends one encoded picture of the screen.
func (s *Stream) WriteFrame(data []byte) error {
	s.mu.Lock()
	w := s.video
	s.mu.Unlock()
	if s.isDone() || w == nil {
		return ErrClosed
	}
	return s.tolerate(w.WriteFrame(data))
}

// WriteOpus sends one Opus packet of the sound that belongs to the screen.
func (s *Stream) WriteOpus(packet []byte) error {
	s.mu.Lock()
	if s.audio == nil && s.room != nil && s.send != nil {
		w, err := s.room.Audio(ScreenAudio, "screen")
		if err != nil {
			s.mu.Unlock()
			return err
		}
		s.audio = w
	}
	w := s.audio
	s.mu.Unlock()
	if s.isDone() || w == nil {
		return ErrClosed
	}
	return s.tolerate(w.WriteOpus(packet))
}

func (s *Stream) tolerate(err error) error {
	if errors.Is(err, ErrClosed) && !s.isDone() {
		return nil
	}
	return err
}

// SetPaused tells viewers that the bot's stream is paused.
func (s *Stream) SetPaused(ctx context.Context, paused bool) error {
	gw, ok := s.c.m.Gateway.(StreamGateway)
	if !ok || s.shared() || s.send == nil {
		return ErrUnsupported
	}
	return gw.SetStreamPaused(ctx, s.Key, paused)
}

// Stop ends the bot's stream, or stops watching another one.
func (s *Stream) Stop(ctx context.Context) error {
	if s.isDone() {
		return nil
	}
	if s.shared() {
		s.end(nil)
		return s.c.update(ctx, func() { s.c.selfStream = false })
	}
	s.end(nil)
	gw, ok := s.c.m.Gateway.(StreamGateway)
	if !ok {
		return ErrUnsupported
	}
	return gw.DeleteStream(ctx, s.Key)
}

// shared reports whether the stream uses the room of the voice connection, as it does on LiveKit.
func (s *Stream) shared() bool { return !s.opts.screen }

// Done is closed when the stream has ended.
func (s *Stream) Done() <-chan struct{} { return s.done }

// Err tells why the stream ended: nil after Stop, otherwise a *StreamError or a connection error.
func (s *Stream) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

func (s *Stream) isDone() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

func (s *Stream) end(err error) {
	s.once.Do(func() {
		s.mu.Lock()
		s.err = err
		s.gen++
		room, video, audio := s.room, s.video, s.audio
		s.mu.Unlock()
		close(s.done)
		m := s.c.m
		m.mu.Lock()
		if m.live[s.Key.String()] == s {
			delete(m.live, s.Key.String())
		}
		m.mu.Unlock()
		if audio != nil {
			_ = audio.Close()
		}
		if video != nil {
			_ = video.Close()
		}
		if room != nil && !s.shared() {
			room.Close()
		}
	})
}

func (m *Manager) streamHandlers(r *fluxer.Router) []func() {
	return []func(){
		fluxer.On(r, func(e *fluxer.StreamServerUpdate) {
			m.mu.Lock()
			s, wait := m.live[e.StreamKey], m.streams[e.StreamKey]
			m.mu.Unlock()
			switch {
			case s != nil:
				go s.regrant(e)
			case wait != nil && e.Endpoint != "":
				offer(wait, streamEvent{grant: e})
			}
		}),
		fluxer.On(r, func(e *fluxer.StreamDelete) {
			m.mu.Lock()
			s, wait := m.live[e.StreamKey], m.streams[e.StreamKey]
			m.mu.Unlock()
			err := &StreamError{Reason: e.Reason}
			if wait != nil {
				offer(wait, streamEvent{err: err})
			}
			if s != nil {
				go s.end(err)
			}
		}),
	}
}

func offer[T any](c chan T, v T) {
	select {
	case c <- v:
	default:
	}
}

func (m *Manager) endStreams(c *Conn) {
	m.mu.Lock()
	var list []*Stream
	for _, s := range m.live {
		if s.c == c {
			list = append(list, s)
		}
	}
	m.mu.Unlock()
	for _, s := range list {
		s.end(fmt.Errorf("%w with the voice connection", ErrClosed))
	}
}
