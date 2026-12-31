package voice_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/invaliduser231/fluxer-go"
	"github.com/invaliduser231/fluxer-go/fluxertest"
	"github.com/invaliduser231/fluxer-go/voice"
)

type fakeWriter struct {
	mu     sync.Mutex
	wrote  [][]byte
	closed bool
}

func (w *fakeWriter) WriteOpus(p []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.wrote = append(w.wrote, bytes.Clone(p))
	return nil
}

func (w *fakeWriter) WriteFrame(p []byte) error { return w.WriteOpus(p) }
func (w *fakeWriter) Pause() error              { return nil }

func (w *fakeWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	return nil
}

func (w *fakeWriter) state() (int, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.wrote), w.closed
}

type fakeRoom struct {
	grant  voice.Grant
	opts   voice.Options
	closed func(error, bool)

	mu     sync.Mutex
	audio  []*fakeWriter
	video  []*fakeWriter
	kinds  []voice.Kind
	exited bool
}

func (r *fakeRoom) Audio(kind voice.Kind, _ string) (voice.AudioWriter, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	w := &fakeWriter{}
	r.audio, r.kinds = append(r.audio, w), append(r.kinds, kind)
	return w, nil
}

func (r *fakeRoom) Video(kind voice.Kind, _ voice.VideoOptions) (voice.VideoWriter, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	w := &fakeWriter{}
	r.video, r.kinds = append(r.video, w), append(r.kinds, kind)
	return w, nil
}

func (r *fakeRoom) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.exited = true
}

func (r *fakeRoom) gone() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.exited
}

type rooms struct {
	mu  sync.Mutex
	all []*fakeRoom
}

func (rs *rooms) connect(_ context.Context, g voice.Grant, opts voice.Options, closed func(error, bool)) (voice.Room, error) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	r := &fakeRoom{grant: g, opts: opts, closed: closed}
	rs.all = append(rs.all, r)
	return r, nil
}

func (rs *rooms) count() int {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return len(rs.all)
}

func (rs *rooms) at(i int) *fakeRoom {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return rs.all[i]
}

func setup(t *testing.T) (*fluxertest.Server, *voice.Manager, *rooms) {
	t.Helper()
	srv := fluxertest.NewServer("1000.secret")
	t.Cleanup(srv.Close)
	srv.SetVoiceEndpoint("wss://livekit.example")
	r := fluxer.NewRouter()
	ready := make(chan struct{}, 1)
	fluxer.On(r, func(*fluxer.Ready) { ready <- struct{}{} })
	s := &fluxer.Session{URL: srv.GatewayURL(), Token: srv.Token, Handler: r.Handle, MinBackoff: 10 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("no ready")
	}
	rs := &rooms{}
	m := voice.NewManager(s, r)
	m.Connect = rs.connect
	m.Timeout = 2 * time.Second
	t.Cleanup(m.Close)
	return srv, m, rs
}

func join(t *testing.T, m *voice.Manager, opts voice.Options) *voice.Conn {
	t.Helper()
	c, err := m.Join(t.Context(), "3", "31", opts)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestJoinMoveLeave(t *testing.T) {
	srv, m, rs := setup(t)
	ctx := t.Context()
	c := join(t, m, voice.Options{SelfDeaf: true})
	g := rs.at(0).grant
	if g.Endpoint != "wss://livekit.example" || g.Token != "voice-token-"+c.ConnectionID() || g.UserID == "" || c.ChannelID() != "31" {
		t.Errorf("grant %+v, conn %s %s", g, c.ConnectionID(), c.ChannelID())
	}
	if again, err := m.Join(ctx, "3", "31", voice.Options{}); err != nil || again != c {
		t.Errorf("second join gave %v, %v", again, err)
	}

	if err := c.SetMute(ctx, true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "mute", func() bool {
		st := srv.VoiceStates()
		return len(st) == 1 && st[0].SelfMute && st[0].SelfDeaf && st[0].ConnectionID == c.ConnectionID()
	})

	if err := c.Move(ctx, "32"); err != nil {
		t.Fatal(err)
	}
	if c.ChannelID() != "32" || rs.count() != 2 || !rs.at(0).gone() {
		t.Errorf("after move: channel %s, %d rooms", c.ChannelID(), rs.count())
	}

	if err := c.Leave(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "leave", func() bool { return len(srv.VoiceStates()) == 0 })
	if !rs.at(1).gone() || m.Conn("3") != nil {
		t.Error("connection kept after leaving")
	}
	if err := c.Move(ctx, "31"); !errors.Is(err, voice.ErrClosed) {
		t.Errorf("got %v", err)
	}
}

func TestJoinRefused(t *testing.T) {
	srv, m, _ := setup(t)
	srv.RefuseNextVoice(fluxer.VoiceChannelFull)
	_, err := m.Join(t.Context(), "3", "31", voice.Options{})
	if ge, ok := errors.AsType[*fluxer.GatewayError](err); !ok || ge.Code != fluxer.VoiceChannelFull {
		t.Errorf("got %v", err)
	}
	if m.Conn("3") != nil {
		t.Error("refused join left a connection")
	}
}

func TestMoveRefused(t *testing.T) {
	srv, m, rs := setup(t)
	c := join(t, m, voice.Options{})
	srv.RefuseNextVoice(fluxer.VoiceChannelFull)
	err := c.Move(t.Context(), "32")
	if ge, ok := errors.AsType[*fluxer.GatewayError](err); !ok || ge.Code != fluxer.VoiceChannelFull {
		t.Errorf("got %v", err)
	}
	if c.ChannelID() != "31" || rs.count() != 1 || rs.at(0).gone() || m.Conn("3") != c {
		t.Errorf("a refused move changed the connection: channel %s, %d rooms", c.ChannelID(), rs.count())
	}
	if err := c.Move(t.Context(), "32"); err != nil || c.ChannelID() != "32" {
		t.Errorf("second move: %v, channel %s", err, c.ChannelID())
	}
}

func TestMoveQueued(t *testing.T) {
	srv, m, _ := setup(t)
	c := join(t, m, voice.Options{})
	srv.QueueNextVoice(20 * time.Millisecond)
	if err := c.Move(t.Context(), "32"); err != nil || c.ChannelID() != "32" {
		t.Errorf("got %v, channel %s", err, c.ChannelID())
	}
}

// silent swallows voice commands, like Fluxer does with some it does not accept.
type silent struct {
	voice.Gateway
	on atomic.Bool
}

func (s *silent) UpdateVoiceState(ctx context.Context, v fluxer.VoiceStateCommand) error {
	if s.on.Load() {
		return nil
	}
	return s.Gateway.UpdateVoiceState(ctx, v)
}

func TestMoveTimesOut(t *testing.T) {
	_, m, _ := setup(t)
	gw := &silent{Gateway: m.Gateway}
	m.Gateway = gw
	c := join(t, m, voice.Options{})
	m.Timeout = 50 * time.Millisecond
	gw.on.Store(true)
	if err := c.Move(t.Context(), "32"); !errors.Is(err, voice.ErrTimeout) {
		t.Errorf("got %v", err)
	}
}

func oggStream(t *testing.T, packets int) io.ReadCloser {
	t.Helper()
	var buf bytes.Buffer
	w, err := voice.NewOggWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	for i := range packets {
		if err := w.WriteOpus([]byte{31 << 3, byte(i)}); err != nil {
			t.Fatal(err)
		}
	}
	return io.NopCloser(&buf)
}

func TestPlayKeepsThePace(t *testing.T) {
	_, m, rs := setup(t)
	c := join(t, m, voice.Options{})
	start := time.Now()
	if err := c.Play(t.Context(), oggStream(t, 11)); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < 200*time.Millisecond || took > 600*time.Millisecond {
		t.Errorf("220 ms of audio took %s", took)
	}
	if n, closed := rs.at(0).audio[0].state(); n != 11 || !closed {
		t.Errorf("%d packets, closed %v", n, closed)
	}

	ctx, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer stop()
	if err := c.Play(ctx, oggStream(t, 500)); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v", err)
	}
	if err := c.Play(t.Context(), io.NopCloser(bytes.NewReader(make([]byte, 100)))); err == nil {
		t.Error("played something that is not ogg")
	}
}

func TestTracksFollowTheConnection(t *testing.T) {
	_, m, rs := setup(t)
	c := join(t, m, voice.Options{})
	track, err := c.OpusTrack("music")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.OpusTrack("more"); !errors.Is(err, voice.ErrBusy) {
		t.Errorf("got %v for a second track", err)
	}
	asked := 0
	camera, err := c.StartVideo(t.Context(), voice.VideoOptions{Codec: voice.H264, OnKeyframeRequest: func() { asked++ }})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Move(t.Context(), "32"); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(track.WriteOpus([]byte{31 << 3, 1}), camera.WriteFrame([]byte{1})); err != nil {
		t.Fatal(err)
	}
	second := rs.at(1)
	if a, _ := second.audio[0].state(); a != 1 {
		t.Error("audio did not reach the new room")
	}
	if v, _ := second.video[0].state(); v != 1 || asked != 1 {
		t.Errorf("video did not reach the new room, %d keyframe requests", asked)
	}
	if err := errors.Join(track.Close(), camera.Close()); err != nil {
		t.Fatal(err)
	}
	if err := track.WriteOpus([]byte{31 << 3, 1}); !errors.Is(err, voice.ErrClosed) {
		t.Errorf("got %v after close", err)
	}
}

func TestRejoinsAfterADrop(t *testing.T) {
	defer voice.SetGrantGrace(20 * time.Millisecond)()
	srv, m, rs := setup(t)
	lost := make(chan error, 1)
	c := join(t, m, voice.Options{SelfMute: true, OnDisconnect: func(err error) { lost <- err }})
	first := c.ConnectionID()
	track, err := c.OpusTrack("music")
	if err != nil {
		t.Fatal(err)
	}
	rs.at(0).closed(errors.New("gone"), true)
	waitFor(t, "a new room", func() bool { return rs.count() == 2 && c.Room() == voice.Room(rs.at(1)) })
	if c.ConnectionID() == first || m.Conn("3") != c {
		t.Errorf("connection %s after %s", c.ConnectionID(), first)
	}
	if err := track.WriteOpus([]byte{31 << 3, 1}); err != nil {
		t.Fatal(err)
	}
	st := srv.VoiceStates()
	if len(st) != 1 || !st[0].SelfMute || st[0].ConnectionID != c.ConnectionID() {
		t.Errorf("voice states %+v", st)
	}

	rs.at(0).closed(errors.New("late"), false)
	rs.at(1).closed(errors.New("removed"), false)
	select {
	case err := <-lost:
		if err.Error() != "removed" {
			t.Errorf("got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("not reported")
	}
	if m.Conn("3") != nil {
		t.Error("lost connection kept")
	}
}

func TestRenewsWithANewSession(t *testing.T) {
	defer voice.SetGrantGrace(20 * time.Millisecond)()
	srv, m, rs := setup(t)
	c := join(t, m, voice.Options{OnDisconnect: func(err error) { t.Errorf("lost: %v", err) }})
	first := c.ConnectionID()
	srv.InvalidateSessions()
	waitFor(t, "a new room", func() bool { return rs.count() == 2 && c.Room() == voice.Room(rs.at(1)) })
	if c.ConnectionID() == first || c.ConnectionID() == "" || m.Conn("3") != c || !rs.at(0).gone() {
		t.Errorf("connection %q after %q, old room closed %v", c.ConnectionID(), first, rs.at(0).gone())
	}
}

func TestParseIdentity(t *testing.T) {
	user, conn, ok := voice.ParseIdentity("user_1189375284394692700_b7f3c2a94e1d4c0f")
	if !ok || user != "1189375284394692700" || conn != "b7f3c2a94e1d4c0f" {
		t.Errorf("got %s %s %v", user, conn, ok)
	}
	for _, bad := range []string{"", "bot_1_2", "user_1", "user__x"} {
		if _, _, ok := voice.ParseIdentity(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
