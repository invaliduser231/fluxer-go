package fluxervoice_test

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/invaliduser231/fluxer-go/voice/internal/fluxervoice"
	"github.com/invaliduser231/fluxer-go/voice/internal/media"
	"github.com/invaliduser231/fluxer-go/voice/internal/voicelab"
)

type peer struct {
	fluxervoice.NopEvents
	*fluxervoice.Conn
	member voicelab.Member

	mu      sync.Mutex
	joined  map[string]bool
	streams map[uint32]fluxervoice.Stream
	frames  map[uint32][]media.Frame
	keys    int
	asked   int
	codec   media.Codec
	limits  []fluxervoice.Limits
	closed  []error
}

func (p *peer) Joined(m fluxervoice.Member) { p.set(func() { p.joined[m.ConnectionID] = true }) }
func (p *peer) Left(m fluxervoice.Member)   { p.set(func() { delete(p.joined, m.ConnectionID) }) }
func (p *peer) Stream(s fluxervoice.Stream) { p.set(func() { p.streams[s.SSRC] = s }) }
func (p *peer) StreamEnded(ssrc uint32)     { p.set(func() { delete(p.streams, ssrc) }) }
func (p *peer) Epoch()                      { p.set(func() { p.keys++ }) }
func (p *peer) KeyframeRequest(uint32)      { p.set(func() { p.asked++ }) }
func (p *peer) SendCodec(c media.Codec)     { p.set(func() { p.codec = c }) }
func (p *peer) Limits(l fluxervoice.Limits) { p.set(func() { p.limits = append(p.limits, l) }) }
func (p *peer) Closed(err error)            { p.set(func() { p.closed = append(p.closed, err) }) }
func (p *peer) Frame(ssrc uint32, f media.Frame) {
	p.set(func() { p.frames[ssrc] = append(p.frames[ssrc], f) })
}

func (p *peer) set(f func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f()
}

func (p *peer) check(f func() bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return f()
}

func (p *peer) find(kind fluxervoice.Kind, m voicelab.Member) (fluxervoice.Stream, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range p.streams {
		if s.Kind == kind && s.Member.ConnectionID == m.ConnectionID {
			return s, true
		}
	}
	return fluxervoice.Stream{}, false
}

func dial(t *testing.T, lab *voicelab.Lab, m voicelab.Member, change func(*fluxervoice.Config)) *peer {
	t.Helper()
	p := &peer{member: m, joined: map[string]bool{}, streams: map[uint32]fluxervoice.Stream{}, frames: map[uint32][]media.Frame{}}
	cfg := fluxervoice.Config{
		Endpoint: lab.Endpoint, Token: lab.Token(m), ServerID: m.ServerID(), ChannelID: m.ChannelID,
		UserID: m.UserID, ConnectionID: m.ConnectionID, Events: p,
		Logger: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})).With("who", m.ConnectionID),
	}
	if change != nil {
		change(&cfg)
	}
	ctx, stop := context.WithTimeout(t.Context(), 15*time.Second)
	defer stop()
	conn, err := fluxervoice.Dial(ctx, cfg)
	if err != nil {
		t.Fatalf("%s: %v", m.ConnectionID, err)
	}
	p.Conn = conn
	t.Cleanup(conn.Close)
	return p
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	within(t, 10*time.Second, what, cond)
}

func within(t *testing.T, d time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func talk(p *peer, mark byte, n int) {
	p.Speak(fluxervoice.SpeakingVoice)
	for i := range n {
		_ = p.SendAudio([]byte{31 << 3, mark, byte(i)}, 20)
		time.Sleep(20 * time.Millisecond)
	}
	_ = p.EndAudio()
}

func hears(to, from *peer, mark byte) func() bool {
	return func() bool {
		s, ok := to.find(fluxervoice.Microphone, from.member)
		if !ok {
			return false
		}
		return to.check(func() bool {
			n := 0
			for _, f := range to.frames[s.SSRC] {
				if bytes.HasPrefix(f.Data, []byte{31 << 3, mark}) {
					n++
				}
			}
			return n >= 40
		})
	}
}

func room(n int) []voicelab.Member {
	guild, channel := voicelab.ID(), voicelab.ID()
	out := make([]voicelab.Member, n)
	for i := range out {
		id := string(rune('a' + i))
		out[i] = voicelab.Member{GuildID: guild, ChannelID: channel, UserID: voicelab.ID(), ConnectionID: "conn-" + id}
	}
	return out
}

func TestLabStageAudio(t *testing.T) {
	lab := voicelab.Open(t)
	t.Parallel()
	who := room(2)
	for i := range who {
		who[i].Stage, who[i].Speaker = true, i == 0
	}
	a, b := dial(t, lab, who[0], nil), dial(t, lab, who[1], nil)
	if a.Encrypted() {
		t.Error("a stage claims to be encrypted")
	}
	talk(a, 1, 50)
	eventually(t, "the speaker's audio", hears(b, a, 1))
}

func TestLabCallAudio(t *testing.T) {
	lab := voicelab.Open(t)
	t.Parallel()
	who := room(3)
	a, b := dial(t, lab, who[0], nil), dial(t, lab, who[1], nil)
	eventually(t, "keys for two", func() bool { return a.Keyed() && b.Keyed() })
	talk(a, 1, 50)
	eventually(t, "a at b", hears(b, a, 1))
	talk(b, 2, 50)
	eventually(t, "b at a", hears(a, b, 2))

	c := dial(t, lab, who[2], nil)
	eventually(t, "keys for three", c.Keyed)
	eventually(t, "one privacy code", func() bool {
		x, _ := a.PrivacyCode()
		y, _ := b.PrivacyCode()
		z, _ := c.PrivacyCode()
		return x != "" && x == y && y == z
	})
	talk(c, 3, 50)
	eventually(t, "c at a", hears(a, c, 3))
	eventually(t, "c at b", hears(b, c, 3))
	talk(a, 4, 50)
	eventually(t, "a at c", hears(c, a, 4))

	b.Close()
	eventually(t, "b to leave", func() bool { return a.check(func() bool { return !a.joined["conn-b"] }) })
	time.Sleep(3 * time.Second)
	talk(a, 5, 50)
	eventually(t, "a at c without b", hears(c, a, 5))
}

func TestLabResume(t *testing.T) {
	lab := voicelab.Open(t)
	t.Parallel()
	proxy := newProxy(t, lab.Endpoint)
	who := room(2)
	a := dial(t, lab, who[0], func(c *fluxervoice.Config) { c.Endpoint = proxy.url })
	b := dial(t, lab, who[1], nil)
	eventually(t, "keys", func() bool { return a.Keyed() && b.Keyed() })
	talk(a, 9, 50)
	eventually(t, "audio before the outage", hears(b, a, 9))
	proxy.cut(300 * time.Millisecond)
	talk(a, 1, 60)
	eventually(t, "audio while signalling is down", hears(b, a, 1))
	eventually(t, "a second socket", func() bool { return proxy.accepted() >= 2 })

	c := dial(t, lab, voicelab.Member{GuildID: who[0].GuildID, ChannelID: who[0].ChannelID, UserID: voicelab.ID(), ConnectionID: "conn-c"}, nil)
	eventually(t, "keys after the resume", c.Keyed)
	talk(c, 2, 50)
	eventually(t, "the newcomer at a", hears(a, c, 2))
	if a.check(func() bool { return len(a.closed) > 0 }) {
		t.Errorf("closed with %v", a.closed)
	}
}

func TestLabVideo(t *testing.T) {
	lab := voicelab.Open(t)
	t.Parallel()
	camera := []fluxervoice.Layer{{Type: "video", RID: "100", Quality: 100, Active: true}}
	for _, codec := range []media.Codec{media.VP8, media.H264} {
		t.Run(codec.String(), func(t *testing.T) {
			who := room(2)
			who[0].ConnectionID, who[1].ConnectionID = "tx-"+voicelab.ID()[:6], "rx-"+voicelab.ID()[:6]
			a := dial(t, lab, who[0], func(c *fluxervoice.Config) {
				c.Layers = camera
				c.Codecs = []fluxervoice.VideoCodec{{Codec: codec, Encode: true}}
			})
			b := dial(t, lab, who[1], func(c *fluxervoice.Config) {
				c.Codecs = []fluxervoice.VideoCodec{{Codec: codec, Decode: true}}
			})
			eventually(t, "keys", func() bool { return a.Keyed() && b.Keyed() })
			eventually(t, "the codec", func() bool { return a.check(func() bool { return a.codec == codec }) })
			if err := a.StartVideo(); err != nil {
				t.Fatal(err)
			}
			eventually(t, "the camera", func() bool { _, ok := b.find(fluxervoice.Camera, who[0]); return ok })
			s, _ := b.find(fluxervoice.Camera, who[0])
			b.Want(s.SSRC, 100)
			layer := a.Layers()[0].SSRC
			frames := pictures(t, codec)
			for i, f := range frames {
				if err := a.SendVideo(layer, f, media.VideoMeta{}); err != nil {
					t.Fatalf("frame %d: %v", i, err)
				}
				time.Sleep(33 * time.Millisecond)
			}
			eventually(t, "pictures", func() bool {
				return b.check(func() bool { return len(b.frames[s.SSRC]) >= len(frames)/2 })
			})
			b.check(func() bool {
				got := b.frames[s.SSRC]
				t.Logf("%d of %d pictures, first is a keyframe: %v", len(got), len(frames), got[0].Keyframe)
				for _, f := range got {
					if !contains(frames, f.Data) {
						t.Errorf("a picture of %d bytes was changed on the way", len(f.Data))
						return false
					}
				}
				return true
			})
			a.StopVideo()
			eventually(t, "the camera to stop", func() bool { _, ok := b.find(fluxervoice.Camera, who[0]); return !ok })
		})
	}
}

func TestLabLimits(t *testing.T) {
	lab := voicelab.OpenReal(t)
	t.Parallel()
	who := room(2)
	change := time.Now().UnixMilli() + 2000
	who[0].QoS = voicelab.QoS(map[string]any{
		"u":  change,
		"k":  map[string]any{"b": 500_000, "f": 15},
		"st": []any{map[string]any{"at": change, "d": map[string]any{"k": map[string]any{"b": 3_000_000, "f": 60}}}},
	})
	a := dial(t, lab, who[0], func(c *fluxervoice.Config) {
		c.Layers = []fluxervoice.Layer{{Type: "video", RID: "100", Quality: 100, Active: true}}
		c.Codecs = []fluxervoice.VideoCodec{{Codec: media.VP8, Encode: true}}
	})
	b := dial(t, lab, who[1], func(c *fluxervoice.Config) {
		c.Codecs = []fluxervoice.VideoCodec{{Codec: media.VP8, Decode: true}}
	})
	if got := a.Layers()[0].MaxBitrate; got != 500_000 {
		t.Errorf("granted %d bits per second", got)
	}
	if err := a.StartVideo(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the camera", func() bool { _, ok := b.find(fluxervoice.Camera, who[0]); return ok })
	s, _ := b.find(fluxervoice.Camera, who[0])
	b.Want(s.SSRC, 100)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	go func() {
		for i, frames := 0, pictures(t, media.VP8); ctx.Err() == nil; i++ {
			_ = a.SendVideo(s.SSRC, frames[i%len(frames)], media.VideoMeta{})
			time.Sleep(33 * time.Millisecond)
		}
	}()
	within(t, 15*time.Second, "the higher limit", func() bool { return a.Layers()[0].MaxBitrate == 3_000_000 })
	a.check(func() bool {
		last := a.limits[len(a.limits)-1]
		if last.Mode != "enforce" || last.Reason == "" || !last.Sources[0].Layers[0].Active || len(a.closed) > 0 {
			t.Errorf("limits %+v, closed %v", last, a.closed)
		}
		return true
	})
}

// contains ignores the length of Annex B start codes.
func contains(all [][]byte, one []byte) bool {
	short := func(b []byte) []byte { return bytes.ReplaceAll(b, []byte{0, 0, 0, 1}, []byte{0, 0, 1}) }
	for _, f := range all {
		if bytes.Equal(short(f), short(one)) {
			return true
		}
	}
	return false
}
