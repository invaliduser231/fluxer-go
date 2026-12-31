package voice

import (
	"context"
	"errors"
	"time"

	"github.com/invaliduser231/fluxer-go"
)

// ErrUnsupported is returned for a feature the media server of the call does not have.
var ErrUnsupported = errors.New("voice: not supported by this call")

// AudioWriter sends the packets of one audio stream.
type AudioWriter interface {
	// WriteOpus sends one 48 kHz Opus packet. The caller keeps the pace.
	WriteOpus(packet []byte) error
	// Pause marks a stretch without audio. The next packet ends it.
	Pause() error
	Close() error
}

// VideoWriter sends the pictures of one video stream.
type VideoWriter interface {
	// WriteFrame sends one encoded picture. A picture that cannot be sent right now is dropped
	// without an error, and OnKeyframeRequest tells when the stream needs a fresh start.
	WriteFrame(data []byte) error
	Close() error
}

// VideoOptions describes a video stream. Bitrate is in bits per second.
type VideoOptions struct {
	Codec     Codec
	Width     int
	Height    int
	FrameRate int
	Bitrate   int
	// OnKeyframeRequest is called when a viewer needs a picture that decodes on its own, such as
	// somebody who just started watching. It must not block.
	OnKeyframeRequest func()
	// OnLimits is called with what the call lets the stream use, at the start and on every change.
	// Pictures above it are dropped on the way. LiveKit has no such limits. It must not block.
	OnLimits func(VideoLimits)
}

// VideoLimits is the most a video stream may use. A Paused stream should stop encoding until the
// next change.
type VideoLimits struct {
	Bitrate   int
	FrameRate int
	Width     int
	Height    int
	Paused    bool
}

// Stats describes the media connection.
type Stats struct {
	RTT time.Duration
	// Loss is the share of sent packets that got lost lately, from 0 to 1.
	Loss float64
	// SendBitrate estimates how many bits per second the connection can send, 0 while unknown.
	SendBitrate int
}

// Room is the media connection behind a Conn. The package has one for LiveKit and one for the
// Fluxer voice server.
type Room interface {
	// Audio starts the Microphone or ScreenAudio stream.
	Audio(kind Kind, name string) (AudioWriter, error)
	// Video starts a Camera or Screen stream.
	Video(kind Kind, opts VideoOptions) (VideoWriter, error)
	// Close leaves the room.
	Close()
}

// Grant is a voice server grant for the user of the session.
type Grant struct {
	fluxer.VoiceServerUpdate
	UserID string
	// StreamKey is set for the grant of a Go Live stream.
	StreamKey string
}

func (g Grant) publishes() bool {
	key, ok := fluxer.ParseStreamKey(g.StreamKey)
	return !ok || key.OwnerID == g.UserID
}

// Connector joins the media room of a grant. It reports what other connections do through opts and
// calls closed once if the room ends without Close. retry tells whether a new grant would help.
type Connector func(ctx context.Context, g Grant, opts Options, closed func(err error, retry bool)) (Room, error)

// Connect joins the room of a grant on the media server it names.
func Connect(ctx context.Context, g Grant, opts Options, closed func(err error, retry bool)) (Room, error) {
	switch {
	case g.P2P:
		return nil, ErrUnsupported
	case g.FluxerVoice || g.StreamKey != "":
		return connectFluxer(ctx, g, opts, closed)
	}
	return connectLiveKit(ctx, g, opts, closed)
}
