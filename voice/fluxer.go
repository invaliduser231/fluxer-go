package voice

import (
	"cmp"
	"context"
	"errors"
	"sync"

	"github.com/invaliduser231/fluxer-go/voice/dave"
	"github.com/invaliduser231/fluxer-go/voice/internal/fluxervoice"
	"github.com/invaliduser231/fluxer-go/voice/internal/media"
)

var mediaCodecs = map[Codec]media.Codec{
	Opus: media.Opus, VP8: media.VP8, VP9: media.VP9, H264: media.H264, H265: media.H265, AV1: media.AV1,
}

var codecNames = map[media.Codec]Codec{
	media.Opus: Opus, media.VP8: VP8, media.VP9: VP9, media.H264: H264, media.H265: H265, media.AV1: AV1,
}

var videoOrder = []Codec{H264, VP8, AV1, VP9, H265}

// fluxerRoom is the Room of a call on the Fluxer voice server.
type fluxerRoom struct {
	fluxervoice.NopEvents
	opts   Options
	closed func(error, bool)

	conn   *fluxervoice.Conn
	dialed chan struct{}
	mu     sync.Mutex
	tracks map[uint32]*Track
	video  *fluxerVideo
}

func connectFluxer(ctx context.Context, g Grant, opts Options, closed func(error, bool)) (Room, error) {
	r := &fluxerRoom{opts: opts, closed: closed, tracks: map[uint32]*Track{}, dialed: make(chan struct{})}
	cfg := fluxervoice.Config{
		Endpoint: g.Endpoint, Token: g.Token, UserID: g.UserID, ChannelID: g.ChannelID, ConnectionID: g.ConnectionID,
		ServerID: cmp.Or(g.StreamKey, g.GuildID, g.ChannelID), Codecs: r.codecs(""), Key: opts.IdentityKey,
		Logger: opts.Logger, Events: r,
	}
	if g.publishes() {
		layer := fluxervoice.Layer{Type: "video", RID: "100", Quality: 100, Active: true}
		if g.StreamKey != "" {
			layer.Type = "screen"
		}
		cfg.Layers = []fluxervoice.Layer{layer}
	}
	if m := g.MediaTransport; m != nil && m.V == 1 {
		cfg.Early = &fluxervoice.EarlyTransport{
			Host: m.Hostname, Port: m.QUICPort,
			Mode: m.QUICTLSAuthentication.Mode, SHA256: m.QUICTLSAuthentication.LeafCertificateSHA256s,
		}
	}
	conn, err := fluxervoice.Dial(ctx, cfg)
	if err != nil {
		return nil, err
	}
	r.conn = conn
	close(r.dialed)
	return r, nil
}

func (r *fluxerRoom) codecs(send Codec) []fluxervoice.VideoCodec {
	var out []fluxervoice.VideoCodec
	if send != "" {
		out = append(out, fluxervoice.VideoCodec{Codec: mediaCodecs[send], Encode: true, Decode: r.opts.ReceiveVideo})
	}
	if r.opts.ReceiveVideo {
		for _, c := range videoOrder {
			if c != send {
				out = append(out, fluxervoice.VideoCodec{Codec: mediaCodecs[c], Decode: true})
			}
		}
	}
	return out
}

func (r *fluxerRoom) engine() *fluxervoice.Conn {
	<-r.dialed
	return r.conn
}

// Close leaves the room.
func (r *fluxerRoom) Close() { r.engine().Close() }

func (r *fluxerRoom) waitReady(ctx context.Context) error { return r.engine().WaitKeyed(ctx) }

func (r *fluxerRoom) privacyCode() (string, error) { return r.engine().PrivacyCode() }

func (r *fluxerRoom) verificationCode(userID, connectionID string) (string, error) {
	return r.engine().VerificationCode(fluxervoice.Member{UserID: userID, ConnectionID: connectionID})
}

// Closed implements fluxervoice.Events.
func (r *fluxerRoom) Closed(err error) {
	r.mu.Lock()
	tracks := r.tracks
	r.tracks = nil
	r.mu.Unlock()
	for _, t := range tracks {
		t.end()
	}
	if err == nil {
		return
	}
	var ce *fluxervoice.CloseError
	retry := !errors.As(err, &ce) || ce.Rejoin()
	r.closed(err, retry)
}

// Speaking implements fluxervoice.Events.
func (r *fluxerRoom) Speaking(m fluxervoice.Member, flags int) {
	if r.opts.OnSpeaking != nil {
		r.opts.OnSpeaking(Speaker{
			UserID: m.UserID, ConnectionID: m.ConnectionID, Speaking: flags != 0,
			Priority: flags&fluxervoice.SpeakingPriority != 0,
		})
	}
}

type fluxerControl struct {
	room *fluxerRoom
	ssrc uint32
}

func (c fluxerControl) quality(percent int) { c.room.engine().Want(c.ssrc, percent) }
func (c fluxerControl) keyframe()           { c.room.engine().RequestKeyframe(c.ssrc) }

// Stream implements fluxervoice.Events.
func (r *fluxerRoom) Stream(s fluxervoice.Stream) {
	kind := Kind(s.Kind)
	if r.opts.OnTrack == nil || kind.Video() && !r.opts.ReceiveVideo {
		return
	}
	r.mu.Lock()
	t, known := r.tracks[s.SSRC]
	if !known {
		t = newTrack(s.Member.UserID, s.Member.ConnectionID, kind, fluxerControl{r, s.SSRC})
	}
	r.tracks[s.SSRC] = t
	for _, l := range s.Layers {
		r.tracks[l.SSRC] = t
	}
	r.mu.Unlock()
	if known {
		return
	}
	if kind.Video() {
		r.engine().Want(s.SSRC, 100)
	}
	r.opts.OnTrack(t)
}

// StreamEnded implements fluxervoice.Events.
func (r *fluxerRoom) StreamEnded(ssrc uint32) {
	r.mu.Lock()
	t := r.tracks[ssrc]
	for k, v := range r.tracks {
		if v == t {
			delete(r.tracks, k)
		}
	}
	r.mu.Unlock()
	if t == nil {
		return
	}
	if t.Kind.Video() {
		r.engine().Want(ssrc, 0)
	}
	t.end()
}

// Frame implements fluxervoice.Events.
func (r *fluxerRoom) Frame(ssrc uint32, f media.Frame) {
	r.mu.Lock()
	t := r.tracks[ssrc]
	r.mu.Unlock()
	if t != nil {
		t.push(Frame{
			Codec: codecNames[f.Codec], Data: f.Data, Timestamp: f.Timestamp, Received: f.Received,
			Captured: f.CaptureTime, Keyframe: f.Keyframe, Lost: f.Lost,
		})
	}
}

// KeyframeRequest implements fluxervoice.Events.
func (r *fluxerRoom) KeyframeRequest(uint32) {
	r.mu.Lock()
	v := r.video
	r.mu.Unlock()
	if v != nil && v.opts.OnKeyframeRequest != nil {
		v.opts.OnKeyframeRequest()
	}
}

// Limits implements fluxervoice.Events.
func (r *fluxerRoom) Limits(fluxervoice.Limits) {
	r.mu.Lock()
	v := r.video
	r.mu.Unlock()
	if v != nil {
		v.limits()
	}
}

// Stats implements fluxervoice.Events.
func (r *fluxerRoom) Stats(s media.Stats) {
	if r.opts.OnStats != nil {
		r.opts.OnStats(Stats{RTT: s.RTT, Loss: s.Loss, SendBitrate: s.SendBitrate})
	}
}

// SendCodec implements fluxervoice.Events.
func (r *fluxerRoom) SendCodec(media.Codec) { r.KeyframeRequest(0) }

type fluxerAudio struct {
	conn  *fluxervoice.Conn
	flags int

	mu    sync.Mutex
	steps opusSteps
	ended bool
}

// Audio starts sending on the audio stream of the connection. A room has only one.
func (r *fluxerRoom) Audio(Kind, string) (AudioWriter, error) {
	flags := fluxervoice.SpeakingVoice
	if r.opts.screen {
		flags = fluxervoice.SpeakingSoundshare
	}
	if r.opts.Priority {
		flags |= fluxervoice.SpeakingPriority
	}
	return &fluxerAudio{conn: r.engine(), flags: flags}, nil
}

func (w *fluxerAudio) WriteOpus(p []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ended {
		return ErrClosed
	}
	packets, err := w.steps.push(p)
	if err != nil {
		return err
	}
	w.conn.Speak(w.flags)
	for _, p := range packets {
		if err := w.conn.SendAudio(p, 0); err != nil {
			return sendResult(err)
		}
	}
	return nil
}

// sendResult hides that a frame was dropped because there is no key yet, the connection is too slow
// or the receivers wait for a keyframe. The next frames may get through.
func sendResult(err error) error {
	switch {
	case errors.Is(err, dave.ErrNoKey), errors.Is(err, media.ErrKeyframeNeeded), errors.Is(err, media.ErrCongested):
		return nil
	case errors.Is(err, fluxervoice.ErrClosed), errors.Is(err, media.ErrClosed):
		return ErrClosed
	}
	return err
}

func (w *fluxerAudio) Pause() error { return w.pause(false) }

func (w *fluxerAudio) pause(end bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ended {
		return nil
	}
	w.steps, w.ended = opusSteps{}, end
	return sendResult(w.conn.EndAudio())
}

func (w *fluxerAudio) Close() error { return w.pause(true) }

type fluxerVideo struct {
	room *fluxerRoom
	conn *fluxervoice.Conn
	ssrc uint32
	opts VideoOptions
}

// Video starts the camera. Screen shares run on a connection of their own, see
// Conn.StartStream.
func (r *fluxerRoom) Video(kind Kind, opts VideoOptions) (VideoWriter, error) {
	if kind != Camera && !r.opts.screen {
		return nil, ErrUnsupported
	}
	if mediaCodecs[opts.Codec] == 0 || opts.Codec == Opus {
		return nil, ErrUnsupported
	}
	conn := r.engine()
	layers := conn.Layers()
	if len(layers) == 0 {
		return nil, fluxervoice.ErrNoVideo
	}
	v := &fluxerVideo{room: r, conn: conn, ssrc: layers[0].SSRC, opts: opts}
	r.mu.Lock()
	r.video = v
	r.mu.Unlock()
	conn.SetCodecs(r.codecs(opts.Codec))
	v.limits()
	return v, conn.StartVideo()
}

func (v *fluxerVideo) limits() {
	if v.opts.OnLimits == nil {
		return
	}
	l := v.conn.Layers()[0]
	out := VideoLimits{Bitrate: l.MaxBitrate, FrameRate: l.MaxFramerate, Paused: v.conn.Paused(l.SSRC)}
	if l.MaxResolution != nil {
		out.Width, out.Height = l.MaxResolution.Width, l.MaxResolution.Height
	}
	v.opts.OnLimits(out)
}

func (v *fluxerVideo) WriteFrame(data []byte) error {
	return sendResult(v.conn.SendVideo(v.ssrc, data, media.VideoMeta{}))
}

func (v *fluxerVideo) Close() error {
	v.conn.StopVideo()
	v.room.mu.Lock()
	defer v.room.mu.Unlock()
	if v.room.video == v {
		v.room.video = nil
	}
	return nil
}
