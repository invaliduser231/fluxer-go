package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/invaliduser231/fluxer-go/voice/internal/voicelab"
)

// labMember is one connection to the real voice server.
type labMember struct {
	*collector
	signal *voicelab.Signal
	plane  *Plane
	video  Source

	wantMu  sync.Mutex
	wants   map[string]any
	quality int
}

func labCodecs(first Codec) []map[string]any {
	out := []map[string]any{{"name": "opus", "type": "audio", "priority": 1000, "payload_type": 120}}
	priority := 2000
	for _, c := range testCodecs[1:] {
		p := priority
		if c.Codec == first {
			p = 1000
		} else {
			priority += 1000
		}
		out = append(out, map[string]any{
			"name": c.Codec.String(), "type": "video", "priority": p,
			"payload_type": c.PayloadType, "rtx_payload_type": c.RTXPayloadType,
		})
	}
	return out
}

func labTransport(s *voicelab.Signal) TransportConfig {
	return TransportConfig{
		Host: s.Ready.IP, ServerName: s.Ready.Hostname, Port: s.Ready.Port, Token: s.Ready.ConnectToken,
		Auth: Auth{Mode: s.Ready.Auth.Mode, LeafSHA256: s.Ready.Auth.SHA256},
	}
}

// labJoin connects a stage member, whose media is not encrypted.
func labJoin(t *testing.T, lab *voicelab.Lab, m voicelab.Member, codec Codec) *labMember {
	t.Helper()
	return labJoinVia(t, lab, m, codec, 0)
}

// labJoinVia connects through another port than the one in Ready when port is not zero.
func labJoinVia(t *testing.T, lab *voicelab.Lab, m voicelab.Member, codec Codec, port int) *labMember {
	t.Helper()
	var streams []map[string]any
	if codec != 0 {
		streams = []map[string]any{
			{"type": "video", "rid": "100", "quality": 100, "active": true, "max_bitrate": 2_500_000, "max_framerate": 30},
		}
	}
	return labJoinWith(t, lab, m, codec, port, streams)
}

func labJoinWith(t *testing.T, lab *voicelab.Lab, m voicelab.Member, codec Codec, port int, streams []map[string]any) *labMember {
	t.Helper()
	ctx := t.Context()
	signal, err := lab.Join(ctx, m, streams)
	must(t, err)
	t.Cleanup(signal.Close)
	target := labTransport(signal)
	if port != 0 {
		target.Host, target.ServerName, target.Port = "127.0.0.1", signal.Ready.IP, port
	}
	tr, err := Dial(ctx, target)
	must(t, err)
	t.Cleanup(func() { _ = tr.Close(CloseLeave, "") })
	desc, err := signal.Select(ctx, labCodecs(codec))
	must(t, err)
	t.Logf("%s: %s", m.UserID, desc)
	out := &labMember{collector: new(collector), signal: signal, wants: map[string]any{"any": 0}, quality: 100}
	out.plane = NewPlane(tr, out.config(signal.Ready.SSRC))
	t.Cleanup(func() { _ = out.plane.Close() })
	must(t, out.plane.AddSource(Source{SSRC: signal.Ready.SSRC, Codec: Opus}))
	for i, s := range signal.Ready.Streams {
		layer := Source{SSRC: s.SSRC, RTXSSRC: s.RTXSSRC, RID: s.RID, Codec: codec, MaxBitrate: s.MaxBitrate}
		must(t, out.plane.AddSource(layer))
		if i == 0 {
			out.video = layer
		}
	}
	go out.follow()
	return out
}

// follow learns the remotes from the signalling and wants all their video.
func (m *labMember) follow() {
	ctx := m.plane.ctx
	for {
		f, err := m.signal.Read(ctx)
		if err != nil {
			return
		}
		switch f.Op {
		case 5:
			var d struct {
				SSRC uint32 `json:"ssrc"`
			}
			_ = json.Unmarshal(f.D, &d)
			_ = m.plane.AddRemote(Remote{SSRC: d.SSRC})
		case 12:
			var d struct {
				Streams []struct {
					SSRC    uint32 `json:"ssrc"`
					RTXSSRC uint32 `json:"rtx_ssrc"`
				} `json:"streams"`
			}
			_ = json.Unmarshal(f.D, &d)
			m.wantMu.Lock()
			for _, s := range d.Streams {
				_ = m.plane.AddRemote(Remote{SSRC: s.SSRC, RTXSSRC: s.RTXSSRC, Video: true})
				m.wants[fmt.Sprint(s.SSRC)] = 0
			}
			m.wantMu.Unlock()
			m.want(m.quality)
		}
	}
}

// want asks for the pictures of everyone in a quality.
func (m *labMember) want(quality int) {
	m.wantMu.Lock()
	defer m.wantMu.Unlock()
	m.quality = quality
	for ssrc := range m.wants {
		if ssrc != "any" {
			m.wants[ssrc] = quality
		}
	}
	_ = m.signal.Send(m.plane.ctx, 15, m.wants)
}

func (m *labMember) speak(ctx context.Context) error {
	return m.signal.Send(ctx, 5, map[string]any{"speaking": 1, "ssrc": m.signal.Ready.SSRC})
}

func (m *labMember) publish(ctx context.Context) error {
	layers := m.signal.Ready.Streams
	var streams []map[string]any
	for _, s := range layers {
		streams = append(streams, map[string]any{
			"type": "video", "rid": s.RID, "ssrc": s.SSRC, "rtx_ssrc": s.RTXSSRC, "quality": s.Quality, "active": true,
		})
	}
	return m.signal.Send(ctx, 12, map[string]any{
		"audio_ssrc": m.signal.Ready.SSRC, "video_ssrc": layers[0].SSRC, "rtx_ssrc": layers[0].RTXSSRC, "streams": streams,
	})
}

func labPair(t *testing.T, codec Codec) (lab *voicelab.Lab, room voicelab.Member, a, b *labMember) {
	lab = voicelab.OpenReal(t)
	room = voicelab.Member{GuildID: voicelab.ID(), ChannelID: voicelab.ID(), Stage: true, Speaker: true}
	first, second := room, room
	first.UserID, first.ConnectionID = "11", "lab-a"
	second.UserID, second.ConnectionID = "22", "lab-b"
	return lab, room, labJoin(t, lab, first, codec), labJoin(t, lab, second, codec)
}

func TestLabAudio(t *testing.T) {
	t.Parallel()
	_, _, a, b := labPair(t, 0)
	ctx := t.Context()
	must(t, a.speak(ctx))
	must(t, b.speak(ctx))
	time.Sleep(200 * time.Millisecond)
	const count = 150
	tick := time.NewTicker(audioFrame)
	defer tick.Stop()
	for i := range count {
		<-tick.C
		must(t, a.plane.SendAudio(a.signal.Ready.SSRC, opusFrame(i), AudioMeta{Level: 30}))
		must(t, b.plane.SendAudio(b.signal.Ready.SSRC, opusFrame(1000+i), AudioMeta{Level: 40}))
	}
	must(t, a.plane.EndAudio(a.signal.Ready.SSRC))
	eventually(t, "the silence frames of A", func() bool { return len(b.got(a.signal.Ready.SSRC)) == count+silenceFrames })
	eventually(t, "the frames of B", func() bool { return len(a.got(b.signal.Ready.SSRC)) == count })
	frames := b.got(a.signal.Ready.SSRC)
	for i, f := range frames[:count] {
		if !bytes.Equal(f.Data, opusFrame(i)) || f.Lost != 0 || !f.HasLevel || f.Level != 30 {
			t.Fatalf("frame %d: %+v", i, f)
		}
		if i > 0 && f.Timestamp-frames[i-1].Timestamp != audioStep {
			t.Fatalf("frame %d is %d ticks after the one before", i, f.Timestamp-frames[i-1].Timestamp)
		}
	}
	if frames[count-1].CaptureTime.IsZero() {
		t.Error("no sender report arrived")
	}
	if s := a.plane.Stats(); s.SendBitrate == 0 || s.RTT == 0 || s.Malformed != 0 {
		t.Errorf("no transport feedback: %+v", s)
	}
}

func TestLabVideo(t *testing.T) {
	t.Parallel()
	for _, codec := range videoCodecs {
		t.Run(codec.String(), func(t *testing.T) {
			t.Parallel()
			_, _, a, b := labPair(t, codec)
			units := clip(t, codec)
			for _, m := range []*labMember{a, b} {
				must(t, m.publish(t.Context()))
			}
			for from, to := range map[*labMember]*labMember{a: b, b: a} {
				eventually(t, "the first picture", func() bool {
					must(t, from.plane.SendVideo(from.video.SSRC, units[0], VideoMeta{}))
					time.Sleep(50 * time.Millisecond)
					return len(to.got(from.video.SSRC)) > 0
				})
				time.Sleep(200 * time.Millisecond)
				seen := len(to.got(from.video.SSRC))
				start := time.Now()
				for i, au := range units {
					must(t, from.plane.SendVideo(from.video.SSRC, au, VideoMeta{}))
					time.Sleep(time.Until(start.Add(time.Duration(i+1) * time.Second / 30)))
				}
				eventually(t, "all frames", func() bool { return len(to.got(from.video.SSRC)) == seen+len(units) })
				checkVideo(t, codec, to.got(from.video.SSRC)[seen:], units)
			}
			t.Logf("A: %+v", a.plane.Stats())
			t.Logf("B: %+v", b.plane.Stats())
		})
	}
}

func TestLabLateJoiner(t *testing.T) {
	t.Parallel()
	lab, room, a, b := labPair(t, VP8)
	must(t, a.publish(t.Context()))
	send := func(i int, key bool) {
		must(t, a.plane.SendVideo(a.video.SSRC, vp8Frame(i, 4000, key), VideoMeta{}))
		time.Sleep(33 * time.Millisecond)
	}
	eventually(t, "the picture at B", func() bool { send(0, true); return len(b.got(a.video.SSRC)) > 0 })
	for i := range 30 {
		send(i, false)
	}
	before := a.requests()
	room.UserID, room.ConnectionID, room.Speaker = "33", "lab-c", false
	c := labJoin(t, lab, room, 0)
	key := false
	eventually(t, "a keyframe request for the late joiner", func() bool { send(100, false); return a.requests() > before })
	eventually(t, "the picture at the late joiner", func() bool {
		send(101, !key)
		key = true
		return len(c.got(a.video.SSRC)) > 5
	})
	if f := c.got(a.video.SSRC)[0]; !f.Keyframe {
		t.Fatal("the late joiner starts with a delta frame")
	}
	before = a.requests()
	time.Sleep(keyframeInterval)
	c.plane.RequestKeyframe(a.video.SSRC)
	eventually(t, "the keyframe request of the late joiner", func() bool { send(102, false); return a.requests() > before })
}

func TestLabRefusesAWrongToken(t *testing.T) {
	t.Parallel()
	lab := voicelab.OpenReal(t)
	signal, err := lab.Join(t.Context(), voicelab.Member{GuildID: voicelab.ID(), ChannelID: voicelab.ID(), UserID: "11", ConnectionID: "a"}, nil)
	must(t, err)
	defer signal.Close()
	cfg := labTransport(signal)
	cfg.Token = bytes.Repeat([]byte{1}, tokenLen)
	_, err = Dial(t.Context(), cfg)
	var closed *CloseError
	if !errors.As(err, &closed) || !closed.Remote || closed.Code != 2 {
		t.Fatalf("got %v", err)
	}
	cfg = labTransport(signal)
	cfg.Auth.LeafSHA256 = slices.Repeat([]string{"00"}, 32)[:1]
	if _, err = Dial(t.Context(), cfg); err == nil {
		t.Fatal("accepted a malformed hash")
	}
	tr, err := Dial(t.Context(), labTransport(signal))
	must(t, err)
	if tr.caps != capsOffered {
		t.Errorf("the server selected %d", tr.caps)
	}
	must(t, tr.Close(CloseLeave, ""))
}

// proxy passes UDP packets to the voice server through a line with a fixed delay each way, and
// drops, repeats and holds back some of them.
type proxy struct {
	front  *net.UDPConn
	server *net.UDPAddr
	delay  time.Duration

	mu     sync.Mutex
	damage func(byte) (bool, bool, time.Duration) // nil: a good network
	backs  map[string]*line
}

type line struct {
	conn     *net.UDPConn
	up, down chan delayed
}

type delayed struct {
	b   []byte
	due time.Time
}

func newProxy(t *testing.T, target string, delay time.Duration) *proxy {
	t.Helper()
	server, err := net.ResolveUDPAddr("udp", target)
	must(t, err)
	front, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	must(t, err)
	p := &proxy{front: front, server: server, delay: delay, backs: make(map[string]*line)}
	t.Cleanup(func() { _ = front.Close() })
	go p.run()
	return p
}

func (p *proxy) port() int { return p.front.LocalAddr().(*net.UDPAddr).Port }

func (p *proxy) damaged(damage func(byte) (bool, bool, time.Duration)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.damage = damage
}

func (p *proxy) run() {
	defer func() {
		for _, l := range p.backs {
			_ = l.conn.Close()
			close(l.up)
		}
	}()
	buf := make([]byte, 2048)
	for {
		n, client, err := p.front.ReadFromUDP(buf)
		if err != nil {
			return
		}
		l := p.backs[client.String()]
		if l == nil {
			conn, err := net.DialUDP("udp", nil, p.server)
			if err != nil {
				return
			}
			l = &line{conn, make(chan delayed, 4096), make(chan delayed, 4096)}
			p.backs[client.String()] = l
			up := func(b []byte) { _, _ = conn.Write(b) }
			down := func(b []byte) { _, _ = p.front.WriteToUDP(b, client) }
			go carry(l.up, up)
			go carry(l.down, down)
			go func() {
				defer close(l.down)
				buf := make([]byte, 2048)
				for {
					n, err := conn.Read(buf)
					if err != nil {
						return
					}
					p.pass(l.down, buf[:n], down)
				}
			}()
		}
		p.pass(l.up, buf[:n], func(b []byte) { _, _ = l.conn.Write(b) })
	}
}

func carry(in <-chan delayed, send func([]byte)) {
	for d := range in {
		time.Sleep(time.Until(d.due))
		send(d.b)
	}
}

func (p *proxy) pass(out chan<- delayed, b []byte, send func([]byte)) {
	p.mu.Lock()
	var drop, dup bool
	var hold time.Duration
	if p.damage != nil {
		drop, dup, hold = p.damage(0)
	}
	p.mu.Unlock()
	if drop {
		return
	}
	d := delayed{bytes.Clone(b), time.Now().Add(p.delay)}
	if hold > 0 {
		time.AfterFunc(p.delay+hold, func() { send(d.b) })
	} else {
		out <- d
	}
	if dup {
		out <- d
	}
}

func TestLabLossyNetwork(t *testing.T) {
	t.Parallel()
	for name, delay := range map[string]time.Duration{"near": 0, "far": 20 * time.Millisecond} {
		t.Run(name, func(t *testing.T) { t.Parallel(); labLossy(t, delay) })
	}
}

func labLossy(t *testing.T, delay time.Duration) {
	lab := voicelab.OpenReal(t)
	room := voicelab.Member{GuildID: voicelab.ID(), ChannelID: voicelab.ID(), Stage: true, Speaker: true}
	first, second := room, room
	first.UserID, first.ConnectionID = "11", "lab-a"
	second.UserID, second.ConnectionID = "22", "lab-b"
	network := newProxy(t, "127.0.0.1:7900", delay)
	a := labJoinVia(t, lab, first, VP8, network.port())
	b := labJoinVia(t, lab, second, VP8, network.port())
	must(t, a.speak(t.Context()))
	must(t, a.publish(t.Context()))
	eventually(t, "the first picture", func() bool {
		must(t, a.plane.SendVideo(a.video.SSRC, vp8Frame(0, 4000, true), VideoMeta{}))
		time.Sleep(50 * time.Millisecond)
		return len(b.got(a.video.SSRC)) > 0
	})
	network.damaged(lossy(7, 4, 2, 5))
	const count, pictures = 500, 250
	tick := time.NewTicker(audioFrame)
	defer tick.Stop()
	asked, keyframes := a.requests(), 0
	for i := 1; i <= count; i++ {
		<-tick.C
		must(t, a.plane.SendAudio(a.signal.Ready.SSRC, opusFrame(i), AudioMeta{Level: 30}))
		if i%2 == 0 {
			key := a.requests() > asked
			if asked = a.requests(); key {
				keyframes++
			}
			must(t, a.plane.SendVideo(a.video.SSRC, vp8Frame(i/2, 4000, key), VideoMeta{}))
		}
	}
	number := func(f Frame) int { return int(be32(f.Data[1:])) }
	eventually(t, "the last frame", func() bool {
		f := b.got(a.video.SSRC)
		return number(f[len(f)-1]) == pictures
	})
	missing, last := 0, 0
	for _, f := range b.got(a.video.SSRC) {
		n := number(f)
		if !bytes.Equal(f.Data, vp8Frame(n, 4000, f.Keyframe)) || n < last || n > last+1 && !f.Keyframe {
			t.Fatalf("frame %d after %d", n, last)
		}
		missing += max(n-last-1, 0)
		last = n
	}
	audio := b.got(a.signal.Ready.SSRC)
	t.Logf("%d of %d video and %d of %d audio frames missing, %d keyframes", missing, pictures, count-len(audio), count, keyframes)
	t.Logf("A: %+v", a.plane.Stats())
	t.Logf("B: %+v", b.plane.Stats())
	if missing > pictures/20 || len(audio) < count*97/100 {
		t.Error("the losses were not repaired")
	}
	if s := a.plane.Stats(); s.PacketsLost == 0 || s.Loss == 0 {
		t.Errorf("the server reported no loss: %+v", s)
	}
	if s := b.plane.Stats(); s.Malformed != 0 || delay > 0 && s.PacketsRecovered == 0 {
		t.Errorf("the parity packets of the server repaired nothing: %+v", s)
	}
}

func TestLabSimulcast(t *testing.T) {
	t.Parallel()
	lab := voicelab.OpenReal(t)
	room := voicelab.Member{GuildID: voicelab.ID(), ChannelID: voicelab.ID(), Stage: true, Speaker: true}
	first, second := room, room
	first.UserID, first.ConnectionID = "11", "lab-a"
	second.UserID, second.ConnectionID = "22", "lab-b"
	a := labJoinWith(t, lab, first, VP8, 0, []map[string]any{
		{"type": "video", "rid": "100", "quality": 100, "active": true, "max_bitrate": 2_500_000, "max_framerate": 30},
		{"type": "video", "rid": "50", "quality": 50, "active": true, "max_bitrate": 600_000, "max_framerate": 30},
	})
	b := labJoin(t, lab, second, 0)
	b.want(50)
	must(t, a.publish(t.Context()))
	layers := a.signal.Ready.Streams
	sizes := map[string]int{"100": 5000, "50": 1500}
	i := 0
	send := func() {
		for _, l := range layers {
			key := i%15 == 0
			must(t, a.plane.SendVideo(l.SSRC, vp8Frame(i, sizes[l.RID], key), VideoMeta{}))
		}
		i++
		time.Sleep(33 * time.Millisecond)
	}
	received := func(size int) int {
		n := 0
		for _, l := range layers {
			for _, f := range b.got(l.SSRC) {
				if len(f.Data) == size {
					n++
				}
			}
		}
		return n
	}
	eventually(t, "the small layer", func() bool { send(); return received(1500) > 10 })
	big := received(5000)
	if big > 0 {
		t.Errorf("%d frames of the large layer without asking for it", big)
	}
	b.want(100)
	eventually(t, "the large layer", func() bool { send(); return received(5000) > 10 })
}

func TestLabEarlySetup(t *testing.T) {
	t.Parallel()
	lab := voicelab.OpenReal(t)
	m := voicelab.Member{GuildID: voicelab.ID(), ChannelID: voicelab.ID(), UserID: "11", ConnectionID: "a"}
	probe, err := lab.Join(t.Context(), voicelab.Member{GuildID: voicelab.ID(), ChannelID: voicelab.ID(), UserID: "12", ConnectionID: "b"}, nil)
	must(t, err)
	defer probe.Close()
	cfg := labTransport(probe)
	cfg.Token, cfg.Early = nil, &Early{Token: lab.Token(m), Binding: [32]byte{1, 2, 3}}
	_, err = Dial(t.Context(), cfg)
	var closed *CloseError
	if !errors.As(err, &closed) || !closed.Remote || closed.Code != 2 {
		t.Fatalf("an early setup without Identify ended with %v", err)
	}

	m.ConnectionID, m.EarlyMedia = "c", bytes.Repeat([]byte{7}, 32)
	m.EarlyToken = lab.Token(m)
	cfg.Early = &Early{Token: m.EarlyToken, Binding: [32]byte(m.EarlyMedia)}
	opened := make(chan error, 1)
	var tr *Transport
	go func() {
		var err error
		tr, err = Dial(t.Context(), cfg)
		opened <- err
	}()
	time.Sleep(100 * time.Millisecond)
	signal, err := lab.Join(t.Context(), m, nil)
	must(t, err)
	defer signal.Close()
	must(t, <-opened)
	defer tr.Close(CloseLeave, "")
	_, err = signal.Select(t.Context(), labCodecs(0))
	must(t, err)
}
