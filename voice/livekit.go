package voice

import (
	"cmp"
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-logr/logr"
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/logger"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/livekit/server-sdk-go/v2/e2ee"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"github.com/pion/webrtc/v4/pkg/media/samplebuilder"
)

// LiveKitRoom is the Room of a call on LiveKit. The embedded room gives access to everything the
// LiveKit SDK can do.
type LiveKitRoom struct {
	*lksdk.Room

	opts Options
	keys *e2ee.ExternalKeyProvider

	mu       sync.Mutex
	speakers map[string]Speaker
}

func init() { lksdk.SetLogger(liveKitLogger(nil)) }

func connectLiveKit(ctx context.Context, g Grant, opts Options, closed func(error, bool)) (Room, error) {
	r := &LiveKitRoom{opts: opts, speakers: map[string]Speaker{}}
	if g.E2EEKey != "" {
		r.keys = e2ee.NewExternalKeyProvider()
		if err := r.keys.SetKeyFromPassphrase(g.E2EEKey, 0); err != nil {
			return nil, err
		}
	}
	cb := lksdk.NewRoomCallback()
	cb.OnTrackSubscribed = r.subscribed
	cb.OnTrackPublished = func(pub *lksdk.RemoteTrackPublication, _ *lksdk.RemoteParticipant) { r.subscribe(pub) }
	cb.OnActiveSpeakersChanged = r.speaking
	cb.OnDisconnectedWithReason = func(reason lksdk.DisconnectionReason) {
		retry := reason == lksdk.Failed || reason == lksdk.OtherReason || reason == lksdk.RoomClosed
		closed(errors.New("voice: "+string(reason)), retry)
	}
	r.Room = lksdk.NewRoom(cb)
	all := opts.OnTrack != nil && opts.ReceiveVideo
	if err := r.JoinWithContextAndToken(ctx, g.Endpoint, g.Token, lksdk.WithAutoSubscribe(all), lksdk.WithLogger(liveKitLogger(opts.Logger))); err != nil {
		return nil, err
	}
	for _, p := range r.GetRemoteParticipants() {
		for _, pub := range p.TrackPublications() {
			if remote, ok := pub.(*lksdk.RemoteTrackPublication); ok {
				r.subscribe(remote)
			}
		}
	}
	return r, nil
}

// liveKitLogger keeps the LiveKit SDK from printing on its own. Its lower levels are left out
// because they contain tokens.
func liveKitLogger(l *slog.Logger) logger.Logger {
	return logger.LogRLogger(logr.FromSlogHandler(warnings{cmp.Or(l, slog.Default()).Handler()}))
}

type warnings struct{ slog.Handler }

func (h warnings) Enabled(ctx context.Context, l slog.Level) bool {
	return l >= slog.LevelWarn && h.Handler.Enabled(ctx, l)
}

func (h warnings) WithAttrs(a []slog.Attr) slog.Handler { return warnings{h.Handler.WithAttrs(a)} }
func (h warnings) WithGroup(name string) slog.Handler   { return warnings{h.Handler.WithGroup(name)} }

// Close leaves the room.
func (r *LiveKitRoom) Close() { r.Disconnect() }

func (r *LiveKitRoom) subscribe(pub *lksdk.RemoteTrackPublication) {
	if r.opts.OnTrack != nil && !r.opts.ReceiveVideo && pub.Kind() == lksdk.TrackKindAudio && !pub.IsSubscribed() {
		_ = pub.SetSubscribed(true)
	}
}

func (r *LiveKitRoom) speaking(list []lksdk.Participant) {
	if r.opts.OnSpeaking == nil {
		return
	}
	now := map[string]Speaker{}
	for _, p := range list {
		if user, conn, ok := ParseIdentity(p.Identity()); ok {
			now[p.Identity()] = Speaker{UserID: user, ConnectionID: conn, Speaking: true}
		}
	}
	r.mu.Lock()
	before := r.speakers
	r.speakers = now
	r.mu.Unlock()
	for id, s := range before {
		if _, still := now[id]; !still {
			s.Speaking = false
			r.opts.OnSpeaking(s)
		}
	}
	for id, s := range now {
		if _, was := before[id]; !was {
			r.opts.OnSpeaking(s)
		}
	}
}

var liveKitKinds = map[livekit.TrackSource]Kind{
	livekit.TrackSource_MICROPHONE: Microphone, livekit.TrackSource_SCREEN_SHARE_AUDIO: ScreenAudio,
	livekit.TrackSource_CAMERA: Camera, livekit.TrackSource_SCREEN_SHARE: Screen,
}

type liveKitControl struct {
	pub    *lksdk.RemoteTrackPublication
	remote *webrtc.TrackRemote
	rp     *lksdk.RemoteParticipant
}

func (c liveKitControl) quality(percent int) {
	c.pub.SetEnabled(percent > 0)
	switch {
	case percent > 66:
		_ = c.pub.SetVideoQuality(livekit.VideoQuality_HIGH)
	case percent > 33:
		_ = c.pub.SetVideoQuality(livekit.VideoQuality_MEDIUM)
	case percent > 0:
		_ = c.pub.SetVideoQuality(livekit.VideoQuality_LOW)
	}
}

func (c liveKitControl) keyframe() { c.rp.WritePLI(c.remote.SSRC()) }

func (r *LiveKitRoom) subscribed(remote *webrtc.TrackRemote, pub *lksdk.RemoteTrackPublication, rp *lksdk.RemoteParticipant) {
	user, conn, ok := ParseIdentity(rp.Identity())
	if !ok || r.opts.OnTrack == nil {
		return
	}
	kind := liveKitKinds[pub.Source()]
	if kind == 0 {
		kind = Microphone
		if pub.Kind() == lksdk.TrackKindVideo {
			kind = Camera
		}
	}
	t := newTrack(user, conn, kind, liveKitControl{pub, remote, rp})
	go r.receive(remote, t)
	r.opts.OnTrack(t)
}

func (r *LiveKitRoom) receive(remote *webrtc.TrackRemote, t *Track) {
	defer t.end()
	_, name, _ := strings.Cut(remote.Codec().MimeType, "/")
	codec := Codec(strings.ToUpper(name))
	if codec == "OPUS" {
		codec = Opus
	}
	depacketizer := depacketizerFor(codec)
	if depacketizer == nil {
		return
	}
	open := func(b []byte) ([]byte, error) { return b, nil }
	if r.keys != nil {
		id, ok := liveKitCryptors[codec]
		if !ok {
			return
		}
		dec, err := lksdk.NewFrameDecryptor(r.keys, id, r.SifTrailer())
		if err != nil {
			return
		}
		open = dec.DecryptFrame
	}
	late := uint16(20)
	if t.Kind.Video() {
		late = 512
	}
	sb := samplebuilder.New(late, depacketizer, remote.Codec().ClockRate)
	for {
		p, _, err := remote.ReadRTP()
		if err != nil {
			return
		}
		sb.Push(p)
		for s := sb.Pop(); s != nil; s = sb.Pop() {
			data, err := open(s.Data)
			if err != nil || len(data) == 0 {
				continue
			}
			t.push(Frame{
				Codec: codec, Data: data, Timestamp: s.PacketTimestamp, Received: time.Now(),
				Keyframe: t.Kind.Video() && isKeyframe(codec, data), Lost: int(s.PrevDroppedPackets),
			})
		}
	}
}

func depacketizerFor(c Codec) rtp.Depacketizer {
	switch c {
	case Opus:
		return &codecs.OpusPacket{}
	case VP8:
		return &codecs.VP8Packet{}
	case VP9:
		return &codecs.VP9Packet{}
	case H264:
		return &codecs.H264Packet{}
	case H265:
		return &codecs.H265Depacketizer{}
	case AV1:
		return &codecs.AV1Depacketizer{}
	}
	return nil
}

var liveKitCryptors = map[Codec]lksdk.Codec{Opus: lksdk.CodecOpus, H264: lksdk.CodecH264, H265: lksdk.CodecH265}

var liveKitCodecs = map[Codec]webrtc.RTPCodecCapability{
	Opus: {MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2},
	VP8:  {MimeType: webrtc.MimeTypeVP8, ClockRate: 90000},
	VP9:  {MimeType: webrtc.MimeTypeVP9, ClockRate: 90000},
	H264: {MimeType: webrtc.MimeTypeH264, ClockRate: 90000, SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f"},
	H265: {MimeType: webrtc.MimeTypeH265, ClockRate: 90000},
	AV1:  {MimeType: webrtc.MimeTypeAV1, ClockRate: 90000},
}

type liveKitWriter struct {
	room  *LiveKitRoom
	pub   *lksdk.LocalTrackPublication
	track *lksdk.LocalTrack
	codec Codec
	step  time.Duration
}

func (r *LiveKitRoom) publish(codec Codec, opts lksdk.TrackPublicationOptions, extra ...lksdk.LocalTrackOptions) (*liveKitWriter, error) {
	capability, ok := liveKitCodecs[codec]
	if !ok {
		return nil, ErrUnsupported
	}
	if r.keys != nil {
		id, ok := liveKitCryptors[codec]
		if !ok {
			return nil, ErrUnsupported
		}
		enc, err := lksdk.NewFrameEncryptor(r.keys, id)
		if err != nil {
			return nil, err
		}
		extra = append(extra, lksdk.WithFrameEncryptor(enc))
		opts.Encryption = livekit.Encryption_GCM
	}
	track, err := lksdk.NewLocalSampleTrack(capability, extra...)
	if err != nil {
		return nil, err
	}
	pub, err := r.LocalParticipant.PublishTrack(track, &opts)
	if err != nil {
		_ = track.Close()
		return nil, err
	}
	return &liveKitWriter{room: r, pub: pub, track: track, codec: codec}, nil
}

// Audio publishes a microphone or screen audio track.
func (r *LiveKitRoom) Audio(kind Kind, name string) (AudioWriter, error) {
	source := livekit.TrackSource_MICROPHONE
	if kind == ScreenAudio {
		source = livekit.TrackSource_SCREEN_SHARE_AUDIO
	}
	w, err := r.publish(Opus, lksdk.TrackPublicationOptions{Name: name, Source: source, Stereo: true})
	if err != nil {
		return nil, err
	}
	return w, nil
}

// Video publishes a camera or screen share track. Encrypted calls take H.264 and H.265 only.
func (r *LiveKitRoom) Video(kind Kind, opts VideoOptions) (VideoWriter, error) {
	source := livekit.TrackSource_CAMERA
	if kind == Screen {
		source = livekit.TrackSource_SCREEN_SHARE
	}
	keyframes := lksdk.WithRTCPHandler(func(p rtcp.Packet) {
		switch p.(type) {
		case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
			if opts.OnKeyframeRequest != nil {
				opts.OnKeyframeRequest()
			}
		}
	})
	w, err := r.publish(opts.Codec, lksdk.TrackPublicationOptions{
		Name: kind.String(), Source: source, VideoWidth: opts.Width, VideoHeight: opts.Height,
	}, keyframes)
	if err != nil {
		return nil, err
	}
	w.step = time.Second / time.Duration(max(opts.FrameRate, 1))
	return w, nil
}

func (w *liveKitWriter) WriteOpus(p []byte) error {
	d := OpusDuration(p)
	if d == 0 {
		return ErrOpusPacket
	}
	return w.write(p, d)
}

func (w *liveKitWriter) WriteFrame(data []byte) error {
	if w.room.keys != nil {
		data = plainAnnexB(w.codec, data)
	}
	return w.write(data, w.step)
}

func (w *liveKitWriter) write(p []byte, d time.Duration) error {
	err := w.track.WriteSample(media.Sample{Data: slices.Clone(p), Duration: d}, nil)
	if errors.Is(err, io.ErrClosedPipe) {
		return ErrClosed
	}
	return err
}

func (w *liveKitWriter) Pause() error { return nil }

func (w *liveKitWriter) Close() error {
	err := w.room.LocalParticipant.UnpublishTrack(w.pub.SID())
	_ = w.track.Close()
	return err
}
