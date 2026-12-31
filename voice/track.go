package voice

import (
	"context"
	"io"
	"sync"
	"time"
)

// Kind tells what a stream carries.
type Kind uint8

// Kinds of streams.
const (
	Microphone Kind = iota + 1
	ScreenAudio
	Camera
	Screen
)

var kindNames = [...]string{"unknown", "microphone", "screen audio", "camera", "screen"}

// String names the kind.
func (k Kind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return kindNames[0]
}

// Video reports whether the stream is a camera or a screen share.
func (k Kind) Video() bool { return k == Camera || k == Screen }

// Codec names the encoding of a frame.
type Codec string

// Codecs of audio and video frames.
const (
	Opus Codec = "opus"
	VP8  Codec = "VP8"
	VP9  Codec = "VP9"
	H264 Codec = "H264"
	H265 Codec = "H265"
	AV1  Codec = "AV1"
)

// Frame is one received frame: an Opus packet, or a complete encoded picture. H.264 and H.265 come
// as Annex B with start codes, AV1 as a temporal unit.
type Frame struct {
	Codec Codec
	Data  []byte
	// Timestamp counts at 48 kHz for audio and at 90 kHz for video.
	Timestamp uint32
	Received  time.Time
	// Captured is the capture time on the clock of the sender, which all streams of that sender
	// share. It is zero while unknown.
	Captured time.Time
	Keyframe bool
	// Lost counts the packets or pictures missing before this frame, as far as known.
	Lost int
}

const (
	audioQueue = 100
	videoQueue = 60
)

type trackControl interface {
	quality(percent int)
	keyframe()
}

// Track is a stream another connection sends.
type Track struct {
	UserID       string
	ConnectionID string
	Kind         Kind

	control trackControl
	frames  chan Frame
	ended   chan struct{}
	once    sync.Once
	mu      sync.Mutex
}

func newTrack(userID, connectionID string, kind Kind, control trackControl) *Track {
	size := audioQueue
	if kind.Video() {
		size = videoQueue
	}
	return &Track{
		UserID: userID, ConnectionID: connectionID, Kind: kind, control: control,
		frames: make(chan Frame, size), ended: make(chan struct{}),
	}
}

// ReadFrame returns the next frame and io.EOF once the stream has ended. A reader that falls more
// than two seconds behind loses the oldest frames, which then count as Lost.
func (t *Track) ReadFrame(ctx context.Context) (Frame, error) {
	select {
	case f := <-t.frames:
		return f, nil
	default:
	}
	select {
	case f := <-t.frames:
		return f, nil
	case <-t.ended:
		select {
		case f := <-t.frames:
			return f, nil
		default:
			return Frame{}, io.EOF
		}
	case <-ctx.Done():
		return Frame{}, ctx.Err()
	}
}

// SetQuality picks the quality of a video stream from 0 to 100. The sender may offer several sizes,
// and 0 stops the stream until the next call.
func (t *Track) SetQuality(percent int) { t.control.quality(min(max(percent, 0), 100)) }

// RequestKeyframe asks the sender of a video stream for a picture that decodes on its own.
func (t *Track) RequestKeyframe() { t.control.keyframe() }

func (t *Track) push(f Frame) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for {
		select {
		case t.frames <- f:
			return
		default:
		}
		select {
		case old := <-t.frames:
			f.Lost += old.Lost + 1
		default:
		}
	}
}

func (t *Track) end() { t.once.Do(func() { close(t.ended) }) }
