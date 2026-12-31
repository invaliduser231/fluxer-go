package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"
)

const (
	micA, micB   = 1000, 2000
	videoA, rtxA = 1001, 1002
)

var testCodecs = []CodecParameters{
	{Opus, 120, 0}, {AV1, 101, 102}, {H265, 103, 104}, {H264, 105, 106}, {VP8, 107, 108}, {VP9, 109, 110},
}

// collector gathers what a plane reports.
type collector struct {
	mu        sync.Mutex
	frames    map[uint32][]Frame
	keyframes int
	stats     Stats
}

func (c *collector) config(ssrc uint32) PlaneConfig {
	c.frames = make(map[uint32][]Frame)
	return PlaneConfig{
		SSRC: ssrc, Codecs: testCodecs,
		OnFrame: func(ssrc uint32, f Frame) {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.frames[ssrc] = append(c.frames[ssrc], f)
		},
		OnKeyframeRequest: func(uint32) { c.mu.Lock(); c.keyframes++; c.mu.Unlock() },
		OnStats:           func(s Stats) { c.mu.Lock(); c.stats = s; c.mu.Unlock() },
	}
}

func (c *collector) got(ssrc uint32) []Frame {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.frames[ssrc]
}

func (c *collector) requests() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.keyframes
}

func eventually(t testing.TB, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// pair connects two planes. A sends to B.
func pair(t testing.TB, r *relay, change func(a, b *PlaneConfig)) (a, b *Plane, ca, cb *collector) {
	t.Helper()
	ca, cb = new(collector), new(collector)
	cfgA, cfgB := ca.config(micA), cb.config(micB)
	if change != nil {
		change(&cfgA, &cfgB)
	}
	ta, tb := r.dial(), r.dial()
	a, b = NewPlane(ta, cfgA), NewPlane(tb, cfgB)
	t.Cleanup(func() { _ = a.Close(); _ = b.Close() })
	must(t, a.AddSource(Source{SSRC: micA, Codec: Opus}))
	must(t, b.AddRemote(Remote{SSRC: micA}))
	must(t, b.AddRemote(Remote{SSRC: videoA, RTXSSRC: rtxA, Video: true}))
	return a, b, ca, cb
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// opusFrame is a frame with a recognizable number.
func opusFrame(i int) []byte {
	return append(binary.BigEndian.AppendUint32([]byte{0xFC}, uint32(i)), bytes.Repeat([]byte{byte(i)}, 60)...)
}

func opusNumber(b []byte) int { return int(be32(b[1:])) }

// vp8Frame is a frame of size bytes that passes as VP8 and has a recognizable number.
func vp8Frame(i, size int, key bool) []byte {
	b := bytes.Repeat([]byte{byte(i)}, size)
	b[0] = 1
	if key {
		b[0] = 0
	}
	binary.BigEndian.PutUint32(b[1:], uint32(i))
	return b
}

// xorSealer stands in for end-to-end encryption.
type xorSealer struct{ fail func(ssrc uint32) bool }

func (xorSealer) Seal(_ Codec, frame []byte) ([]byte, error) { return flip(frame), nil }

func (s xorSealer) Open(ssrc uint32, _ Codec, frame []byte) ([]byte, error) {
	if len(frame) == 0 || frame[len(frame)-1] != 0xFA || s.fail != nil && s.fail(ssrc) {
		return nil, errors.New("not sealed")
	}
	out := flip(frame[:len(frame)-1])
	return out[:len(out)-1], nil
}

// flip leaves the first bytes in the clear like the real cipher does for VP8.
func flip(b []byte) []byte {
	out := append(bytes.Clone(b), 0xFA)
	for i := 10; i < len(b); i++ {
		out[i] ^= 0x5A
	}
	return out
}

func TestAudioSurvivesABadNetwork(t *testing.T) {
	t.Parallel()
	r := newRelay(t, nil)
	a, _, _, cb := pair(t, r, func(a, b *PlaneConfig) { a.Sealer, b.Opener = xorSealer{}, xorSealer{} })
	r.mu.Lock()
	r.damage = lossy(1, 5, 5, 20)
	r.mu.Unlock()
	const count = 200
	for i := range count {
		must(t, a.SendAudio(micA, opusFrame(i), AudioMeta{Level: 33}))
		time.Sleep(5 * time.Millisecond)
	}
	must(t, a.EndAudio(micA))
	eventually(t, "the silence frames", func() bool {
		f := cb.got(micA)
		return len(f) > 0 && bytes.Equal(f[len(f)-1].Data, opusSilence)
	})
	last, lost, missing := -1, 0, 0
	var first uint32
	for _, f := range cb.got(micA) {
		if f.Codec != Opus || f.Received.IsZero() {
			t.Fatalf("incomplete frame %+v", f)
		}
		if bytes.Equal(f.Data, opusSilence) {
			continue
		}
		n := opusNumber(f.Data)
		if !bytes.Equal(f.Data, opusFrame(n)) {
			t.Fatalf("frame %d is damaged: %x", n, f.Data)
		}
		if n <= last {
			t.Fatalf("frame %d after %d", n, last)
		}
		if last < 0 {
			first = f.Timestamp - uint32(n)*audioStep
		} else {
			missing += n - last - 1
			lost += f.Lost
		}
		if f.Timestamp != first+uint32(n)*audioStep {
			t.Fatalf("frame %d has the timestamp of another one", n)
		}
		if f.HasLevel && f.Level != 33 {
			t.Fatalf("got level %d", f.Level)
		}
		last = n
	}
	if missing != lost || missing > count/20 {
		t.Fatalf("%d frames are missing, %d reported lost", missing, lost)
	}
}

func TestAudioTimestampsContinueOverPauses(t *testing.T) {
	t.Parallel()
	r := newRelay(t, nil)
	a, _, _, cb := pair(t, r, nil)
	must(t, a.SendAudio(micA, opusFrame(0), AudioMeta{}))
	must(t, a.EndAudio(micA))
	eventually(t, "five silence frames", func() bool { return len(cb.got(micA)) == 6 })
	time.Sleep(300 * time.Millisecond)
	must(t, a.SendAudio(micA, opusFrame(1), AudioMeta{}))
	must(t, a.SendAudio(micA, opusFrame(2), AudioMeta{}))
	eventually(t, "the next frames", func() bool { return len(cb.got(micA)) == 8 })
	got := cb.got(micA)
	for i := range 5 {
		if d := got[i+1].Timestamp - got[i].Timestamp; d != audioStep {
			t.Fatalf("step %d is %d", i, d)
		}
	}
	pause := time.Duration(got[6].Timestamp-got[5].Timestamp) * time.Second / audioClock
	if real := got[6].Received.Sub(got[5].Received); pause < real-40*time.Millisecond || pause > real+40*time.Millisecond {
		t.Fatalf("the timestamp moved %v in %v", pause, real)
	}
	if got[7].Timestamp-got[6].Timestamp != audioStep || got[6].Lost != 0 {
		t.Fatalf("the stream did not continue: %+v", got[6:])
	}
}

func checkVideo(t *testing.T, codec Codec, frames []Frame, want [][]byte) {
	t.Helper()
	if len(frames) != len(want) {
		t.Fatalf("got %d frames, want %d", len(frames), len(want))
	}
	for i, f := range frames {
		if f.Codec != codec || !bytes.Equal(f.Data, normal(codec, want[i])) || f.Keyframe != isKeyframe(codec, want[i]) {
			t.Fatalf("frame %d differs", i)
		}
		if i > 0 && !after(f.Timestamp, frames[i-1].Timestamp) {
			t.Fatalf("frame %d is not newer", i)
		}
	}
}

func TestVideoOfEveryCodec(t *testing.T) {
	for _, codec := range videoCodecs {
		t.Run(codec.String(), func(t *testing.T) {
			t.Parallel()
			r := newRelay(t, nil)
			a, _, ca, cb := pair(t, r, nil)
			must(t, a.AddSource(Source{SSRC: videoA, RTXSSRC: rtxA, Codec: codec, RID: "100"}))
			units := clip(t, codec)
			if err := a.SendVideo(videoA, units[1], VideoMeta{}); !errors.Is(err, ErrKeyframeNeeded) {
				t.Fatalf("a stream started with a delta frame: %v", err)
			}
			eventually(t, "a keyframe request", func() bool { return ca.requests() == 1 })
			start := time.Now()
			for i, au := range units {
				must(t, a.SendVideo(videoA, au, VideoMeta{Captured: start.Add(time.Duration(i) * time.Second / 30)}))
				time.Sleep(3 * time.Millisecond)
			}
			eventually(t, "all frames", func() bool { return len(cb.got(videoA)) >= len(units) })
			checkVideo(t, codec, cb.got(videoA), units)
			got := cb.got(videoA)
			if step := got[29].Timestamp - got[0].Timestamp; step < 29*3000-29 || step > 29*3000 {
				t.Fatalf("29 frames took %d ticks", step)
			}
		})
	}
}

func TestVideoSurvivesABadNetwork(t *testing.T) {
	t.Parallel()
	r := newRelay(t, nil)
	a, b, ca, cb := pair(t, r, func(a, b *PlaneConfig) { a.Sealer, b.Opener = xorSealer{}, xorSealer{} })
	must(t, a.AddSource(Source{SSRC: videoA, RTXSSRC: rtxA, Codec: VP8, RID: "100"}))
	r.mu.Lock()
	r.damage = lossy(2, 5, 3, 10)
	r.mu.Unlock()
	const count = 150
	key := true
	sent := 0
	for i := range count {
		err := a.SendVideo(videoA, vp8Frame(i, 6000, key || ca.requests() > sent), VideoMeta{})
		must(t, err)
		sent = ca.requests()
		key = false
		time.Sleep(10 * time.Millisecond)
	}
	eventually(t, "the last frame", func() bool {
		f := cb.got(videoA)
		return len(f) > 0 && int(be32(f[len(f)-1].Data[1:])) == count-1
	})
	last, gaps := -1, 0
	for _, f := range cb.got(videoA) {
		n := int(be32(f.Data[1:]))
		if !bytes.Equal(f.Data, vp8Frame(n, 6000, f.Keyframe)) {
			t.Fatalf("frame %d is damaged", n)
		}
		if n != last+1 {
			gaps++
			if n <= last || !f.Keyframe || f.Lost == 0 {
				t.Fatalf("frame %d after %d without a keyframe", n, last)
			}
		}
		last = n
	}
	if gaps > 1 {
		t.Errorf("%d gaps with 5%% loss, retransmission does not work", gaps)
	}
	s := a.Stats()
	if s.PacketsLost == 0 || s.SendBitrate == 0 || s.RTT == 0 {
		t.Errorf("no loss, bitrate or round trip time in %+v", s)
	}
	if s := b.Stats(); s.Malformed != 0 || s.FramesReceived == 0 {
		t.Errorf("receiver: %+v", s)
	}
}

func TestVideoRecoversWithAKeyframe(t *testing.T) {
	t.Parallel()
	r := newRelay(t, nil)
	a, _, ca, cb := pair(t, r, nil)
	must(t, a.AddSource(Source{SSRC: videoA, RTXSSRC: rtxA, Codec: VP8}))
	must(t, a.SendVideo(videoA, vp8Frame(0, 3000, true), VideoMeta{}))
	must(t, a.SendVideo(videoA, vp8Frame(1, 3000, false), VideoMeta{}))
	eventually(t, "the first frames", func() bool { return len(cb.got(videoA)) == 2 })
	r.mu.Lock()
	r.damage = func(byte) (bool, bool, time.Duration) { return true, false, 0 }
	r.mu.Unlock()
	must(t, a.SendVideo(videoA, vp8Frame(2, 3000, false), VideoMeta{}))
	time.Sleep(50 * time.Millisecond)
	r.mu.Lock()
	r.damage = func(kind byte) (bool, bool, time.Duration) { return kind == kindRTX || kind == kindFEC, false, 0 }
	r.mu.Unlock()
	i := 3
	eventually(t, "a keyframe request", func() bool {
		must(t, a.SendVideo(videoA, vp8Frame(i, 3000, false), VideoMeta{}))
		i++
		time.Sleep(10 * time.Millisecond)
		return ca.requests() > 0
	})
	if n := len(cb.got(videoA)); n != 2 {
		t.Fatalf("%d frames were delivered over the gap", n)
	}
	must(t, a.SendVideo(videoA, vp8Frame(i, 3000, true), VideoMeta{}))
	must(t, a.SendVideo(videoA, vp8Frame(i+1, 3000, false), VideoMeta{}))
	eventually(t, "the keyframe", func() bool { return len(cb.got(videoA)) == 4 })
	if f := cb.got(videoA)[2]; !f.Keyframe || f.Lost == 0 || int(be32(f.Data[1:])) != i {
		t.Fatalf("resumed with %+v", f)
	}
}

func TestVideoWaitsForALateKeyframe(t *testing.T) {
	t.Parallel()
	r := newRelay(t, nil)
	a, _, _, cb := pair(t, r, nil)
	must(t, a.AddSource(Source{SSRC: videoA, RTXSSRC: rtxA, Codec: VP8}))
	r.mu.Lock()
	r.streams = func() (bool, time.Duration) { return false, 80 * time.Millisecond }
	r.mu.Unlock()
	for i := range 20 {
		must(t, a.SendVideo(videoA, vp8Frame(i, 2500, i%10 == 0), VideoMeta{}))
		time.Sleep(10 * time.Millisecond)
	}
	eventually(t, "all frames", func() bool { return len(cb.got(videoA)) == 20 })
	for i, f := range cb.got(videoA) {
		if int(be32(f.Data[1:])) != i || f.Lost != 0 {
			t.Fatalf("frame %d is out of place: %+v", i, f.Lost)
		}
	}
}

func TestUndecryptableVideoAsksForAKeyframe(t *testing.T) {
	t.Parallel()
	r := newRelay(t, nil)
	var mu sync.Mutex
	locked := true
	a, b, ca, cb := pair(t, r, func(a, b *PlaneConfig) {
		a.Sealer = xorSealer{}
		b.Opener = xorSealer{fail: func(uint32) bool { mu.Lock(); defer mu.Unlock(); return locked }}
	})
	must(t, a.AddSource(Source{SSRC: videoA, RTXSSRC: rtxA, Codec: VP8}))
	must(t, a.SendVideo(videoA, vp8Frame(0, 100, true), VideoMeta{}))
	eventually(t, "a keyframe request", func() bool { return ca.requests() == 1 })
	mu.Lock()
	locked = false
	mu.Unlock()
	must(t, a.SendVideo(videoA, vp8Frame(1, 100, false), VideoMeta{}))
	must(t, a.SendVideo(videoA, vp8Frame(2, 100, true), VideoMeta{}))
	eventually(t, "the next keyframe", func() bool { return len(cb.got(videoA)) > 0 })
	if f := cb.got(videoA)[0]; !f.Keyframe || int(be32(f.Data[1:])) != 2 || b.Stats().Undecryptable != 1 {
		t.Fatalf("got frame %d first", be32(f.Data[1:]))
	}
}

func TestCaptureTimesShareAClock(t *testing.T) {
	t.Parallel()
	r := newRelay(t, nil)
	a, _, _, cb := pair(t, r, nil)
	must(t, a.AddSource(Source{SSRC: videoA, RTXSSRC: rtxA, Codec: VP8}))
	var at []time.Time
	tick := time.NewTicker(audioFrame)
	defer tick.Stop()
	for i := range 80 {
		<-tick.C
		at = append(at, time.Now())
		must(t, a.SendAudio(micA, opusFrame(i), AudioMeta{}))
		must(t, a.SendVideo(videoA, vp8Frame(i, 200, i == 0), VideoMeta{Captured: at[i]}))
	}
	eventually(t, "all frames", func() bool { return len(cb.got(videoA)) == 80 && len(cb.got(micA)) == 80 })
	video, audio := cb.got(videoA)[79].CaptureTime, cb.got(micA)[79].CaptureTime
	if d := video.Sub(at[79]); d < -30*time.Millisecond || d > 30*time.Millisecond {
		t.Errorf("the video capture time is off by %v", d)
	}
	if d := audio.Sub(at[79].Add(-audioFrame)); d < -40*time.Millisecond || d > 40*time.Millisecond {
		t.Errorf("the audio capture time is off by %v", d)
	}
}

func TestPlaneLeavesNothingBehind(t *testing.T) {
	before := runtime.NumGoroutine()
	t.Run("planes", func(t *testing.T) {
		r := newRelay(t, nil)
		a, b, _, _ := pair(t, r, nil)
		must(t, a.AddSource(Source{SSRC: videoA, RTXSSRC: rtxA, Codec: VP8}))
		for i := range 20 {
			must(t, a.SendAudio(micA, opusFrame(i), AudioMeta{}))
			must(t, a.SendVideo(videoA, vp8Frame(i, 60_000, i%5 == 0), VideoMeta{}))
		}
		must(t, a.Close())
		if err := a.SendAudio(micA, opusFrame(0), AudioMeta{}); !errors.Is(err, ErrClosed) {
			t.Errorf("a closed plane sent audio: %v", err)
		}
		_ = b.t.Close(CloseLeave, "")
		must(t, b.Close())
	})
	eventually(t, "the goroutines to end", func() bool { return runtime.NumGoroutine() <= before })
}

func TestCircuitBreaker(t *testing.T) {
	now := time.Now()
	var b breaker
	step := func(n int, received, lost int) (tripped int) {
		for i := range n {
			now = now.Add(100 * time.Millisecond)
			b.sent(now)
			if received+lost > 0 {
				b.feedback(now, received, lost)
			}
			if b.tripped(now) {
				return i + 1
			}
		}
		return 0
	}
	if n := step(200, 0, 0); n != 0 {
		t.Fatalf("tripped after %d without any feedback before", n)
	}
	if n := step(200, 6, 4); n != 0 {
		t.Fatalf("tripped after %d at 40%% loss", n)
	}
	if n := step(200, 0, 0); n < 50 || n > 52 {
		t.Fatalf("silence tripped after %d steps, want 5 s", n)
	}
	b = breaker{}
	if n := step(300, 4, 6); n < 100 || n > 112 {
		t.Fatalf("loss tripped after %d steps, want 10 s", n)
	}
}

func TestPlaneActsOnTheCircuitBreaker(t *testing.T) {
	r := newRelay(t, nil)
	a, _, _, _ := pair(t, r, nil)
	a.up.mu.Lock()
	a.up.breaker = breaker{armed: true, waiting: time.Now().Add(-breakerSilence), unanswered: breakerPacketsMin}
	a.up.mu.Unlock()
	select {
	case <-a.t.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("the transport is still open")
	}
	var closed *CloseError
	if !errors.As(a.t.Err(), &closed) || closed.Remote || closed.Code != CloseTransportFailure {
		t.Fatalf("got %v", a.t.Err())
	}
}

func ExampleCodec() {
	c, ok := ParseCodec("H264")
	fmt.Println(c, ok, c.Video())
	// Output: H264 true true
}
