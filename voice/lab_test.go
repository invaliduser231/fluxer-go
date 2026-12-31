package voice_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/invaliduser231/fluxer-go"
	"github.com/invaliduser231/fluxer-go/voice"
	"github.com/invaliduser231/fluxer-go/voice/internal/voicelab"
)

// labGateway answers voice and stream commands with grants for the lab server.
type labGateway struct {
	lab    *voicelab.Lab
	router *fluxer.Router
	user   string
	stream string

	mu     sync.Mutex
	conn   string
	states []fluxer.VoiceStateCommand
}

func (g *labGateway) User() fluxer.User { return fluxer.User{ID: g.user} }

func (g *labGateway) dispatch(event string, v any) {
	data, _ := json.Marshal(v)
	go g.router.Handle(event, data)
}

func (g *labGateway) UpdateVoiceState(_ context.Context, v fluxer.VoiceStateCommand) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.states = append(g.states, v)
	if v.ChannelID == "" || v.ConnectionID != "" || !v.FluxerVoice {
		return nil
	}
	g.conn = "bot-" + voicelab.ID()
	m := voicelab.Member{GuildID: v.GuildID, ChannelID: v.ChannelID, UserID: g.user, ConnectionID: g.conn}
	g.dispatch("VOICE_SERVER_UPDATE", fluxer.VoiceServerUpdate{
		FluxerVoice: true, Token: g.lab.Token(m), Endpoint: g.lab.Endpoint, ConnectionID: g.conn, GuildID: v.GuildID, ChannelID: v.ChannelID,
	})
	return nil
}

func (g *labGateway) grantStream(key fluxer.StreamKey) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	m := voicelab.Member{
		GuildID: key.GuildID, ChannelID: key.ChannelID, UserID: g.user, ConnectionID: g.conn, Stream: g.stream, Owner: key.OwnerID,
	}
	g.dispatch("STREAM_SERVER_UPDATE", fluxer.StreamServerUpdate{
		StreamKey: key.String(), GuildID: key.GuildID, Token: g.lab.Token(m), Endpoint: g.lab.Endpoint,
	})
	return nil
}

func (g *labGateway) CreateStream(_ context.Context, guildID, channelID string) error {
	return g.grantStream(fluxer.StreamKey{GuildID: guildID, ChannelID: channelID, OwnerID: g.user})
}

func (g *labGateway) WatchStream(_ context.Context, key fluxer.StreamKey) error {
	return g.grantStream(key)
}
func (g *labGateway) PingStream(_ context.Context, key fluxer.StreamKey) error {
	return g.grantStream(key)
}

func (g *labGateway) DeleteStream(_ context.Context, key fluxer.StreamKey) error {
	g.dispatch("STREAM_DELETE", fluxer.StreamDelete{StreamKey: key.String(), Reason: fluxer.StreamEndUserRequested})
	return nil
}

func (g *labGateway) SetStreamPaused(context.Context, fluxer.StreamKey, bool) error { return nil }

type bot struct {
	*voice.Conn
	gw     *labGateway
	tracks chan *voice.Track
}

func labBots(t *testing.T, n int) []*bot {
	t.Helper()
	lab := voicelab.Open(t)
	guild, channel, stream := voicelab.ID(), voicelab.ID(), voicelab.ID()
	out := make([]*bot, n)
	for i := range out {
		r := fluxer.NewRouter()
		b := &bot{gw: &labGateway{lab: lab, router: r, user: voicelab.ID(), stream: stream}, tracks: make(chan *voice.Track, 8)}
		m := voice.NewManager(b.gw, r)
		t.Cleanup(m.Close)
		var err error
		b.Conn, err = m.Join(t.Context(), guild, channel, voice.Options{
			ReceiveVideo: true, OnTrack: func(tr *voice.Track) { b.tracks <- tr },
		})
		if err != nil {
			t.Fatal(err)
		}
		out[i] = b
	}
	return out
}

func (b *bot) next(t *testing.T, kind voice.Kind) *voice.Track {
	t.Helper()
	for {
		select {
		case tr := <-b.tracks:
			if tr.Kind == kind {
				return tr
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("no %s track", kind)
		}
	}
}

func count(t *testing.T, tr *voice.Track, want int) (first voice.Frame) {
	t.Helper()
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	for i := range want {
		f, err := tr.ReadFrame(ctx)
		if err != nil {
			t.Fatalf("%s frame %d: %v", tr.Kind, i, err)
		}
		if i == 0 {
			first = f
		}
	}
	return first
}

func TestLabPlayRecord(t *testing.T) {
	bots := labBots(t, 2)
	t.Parallel()
	a, b := bots[0], bots[1]
	song, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "sine=duration=2",
		"-c:a", "libopus", "-frame_duration", "60", "-f", "ogg", "-").Output()
	if err != nil {
		t.Skip("ffmpeg cannot encode opus")
	}
	played := make(chan error, 1)
	go func() { played <- a.Play(t.Context(), readCloser{bytes.NewReader(song)}) }()
	tr := b.next(t, voice.Microphone)
	if tr.UserID != a.gw.user || tr.ConnectionID != a.ConnectionID() {
		t.Errorf("track of %s %s", tr.UserID, tr.ConnectionID)
	}
	count(t, tr, 95)
	if err := <-played; err != nil {
		t.Fatal(err)
	}
	x, err := a.PrivacyCode()
	y, _ := b.PrivacyCode()
	if err != nil || x != y {
		t.Errorf("privacy codes %q and %q, %v", x, y, err)
	}
	x, err = a.VerificationCode(b.gw.user, b.ConnectionID())
	y, _ = b.VerificationCode(a.gw.user, a.ConnectionID())
	if err != nil || x != y || x == "" {
		t.Errorf("verification codes %q and %q, %v", x, y, err)
	}
}

type readCloser struct{ *bytes.Reader }

func (readCloser) Close() error { return nil }

func TestLabGoLive(t *testing.T) {
	bots := labBots(t, 2)
	t.Parallel()
	a, b := bots[0], bots[1]
	frames := vp8(t)
	asked := make(chan struct{}, 8)
	live, err := a.StartStream(t.Context(), voice.VideoOptions{Codec: voice.VP8, FrameRate: 30, OnKeyframeRequest: func() {
		select {
		case asked <- struct{}{}:
		default:
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	watch, err := b.WatchStream(t.Context(), a.gw.user)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	go func() {
		for i := 0; ctx.Err() == nil; i++ {
			_ = live.WriteFrame(frames[i%len(frames)])
			_ = live.WriteOpus([]byte{31 << 3, byte(i)})
			time.Sleep(20 * time.Millisecond)
		}
	}()
	video := b.next(t, voice.Screen)
	if first := count(t, video, 30); !first.Keyframe || first.Codec != voice.VP8 {
		t.Errorf("first picture: %s, keyframe %v", first.Codec, first.Keyframe)
	}
	select {
	case <-asked:
	case <-time.After(time.Second):
		t.Error("nobody asked the sender for a keyframe")
	}
	if err := watch.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := live.Stop(t.Context()); err != nil || live.Err() != nil {
		t.Errorf("stop: %v, %v", err, live.Err())
	}
	if a.Room() == nil || b.Room() == nil {
		t.Error("the voice connection ended with the stream")
	}
}

func h264(t *testing.T) [][]byte {
	t.Helper()
	out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=duration=1:size=640x360:rate=30",
		"-pix_fmt", "yuv420p", "-c:v", "libopenh264", "-b:v", "1M", "-g", "15", "-bsf:v", "h264_metadata=aud=insert", "-f", "h264", "-").Output()
	if err != nil {
		t.Skip("ffmpeg cannot encode H.264")
	}
	aud := []byte{0, 0, 0, 1, 9}
	var frames [][]byte
	for _, p := range bytes.Split(out, aud)[1:] {
		frames = append(frames, append(bytes.Clone(aud), p...))
	}
	return frames
}

func vp8(t *testing.T) [][]byte {
	t.Helper()
	out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=duration=1:size=640x360:rate=30",
		"-c:v", "libvpx", "-deadline", "realtime", "-b:v", "1M", "-g", "15", "-f", "ivf", "-").Output()
	if err != nil {
		t.Skip("ffmpeg cannot encode VP8")
	}
	var frames [][]byte
	for b := out[32:]; len(b) > 12; {
		n := int(b[0]) | int(b[1])<<8 | int(b[2])<<16
		frames = append(frames, b[12:12+n])
		b = b[12+n:]
	}
	return frames
}
