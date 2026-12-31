// Package fluxervoice is the client side of a connection to the Fluxer voice server: the signalling
// WebSocket, the end-to-end encryption group and the roster on top of the media plane.
package fluxervoice

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/invaliduser231/fluxer-go/voice/dave"
	"github.com/invaliduser231/fluxer-go/voice/internal/media"
)

// VideoCodec is a video codec this side can send or receive, in order of preference.
type VideoCodec struct {
	Codec  media.Codec
	Encode bool
	Decode bool
}

// EarlyTransport names the media transport a grant already contains, so that it can open next to
// the signalling connection.
type EarlyTransport struct {
	Host   string
	Port   int
	Mode   string
	SHA256 []string
}

// Config describes one connection. ServerID is the guild, the channel of a call, or a stream key.
type Config struct {
	Endpoint     string
	Token        string
	ServerID     string
	ChannelID    string
	UserID       string
	ConnectionID string
	Codecs       []VideoCodec
	Layers       []Layer
	Early        *EarlyTransport
	Key          *dave.SigningKey
	Logger       *slog.Logger
	HTTP         *http.Client
	Events       Events
}

func (c Config) streaming() bool { return strings.Contains(c.ServerID, ":") }

// Member is another connection in the room.
type Member struct {
	UserID       string
	ConnectionID string
	Mobile       bool
}

// Kind tells what a remote stream carries.
type Kind uint8

// Kinds of remote streams.
const (
	Microphone Kind = iota + 1
	ScreenAudio
	Camera
	Screen
)

// Stream is a remote stream. Layers holds the simulcast layers of a video stream, best first.
type Stream struct {
	Member Member
	Kind   Kind
	SSRC   uint32
	Layers []Layer
}

// Events receives what happens on a connection. All calls but Frame and Stats come one after another
// from the signalling goroutine. None of them may block.
type Events interface {
	Joined(m Member)
	Left(m Member)
	Speaking(m Member, flags int)
	Stream(s Stream)
	StreamEnded(ssrc uint32)
	Frame(ssrc uint32, f media.Frame)
	// KeyframeRequest reports that a receiver needs a keyframe of a local layer.
	KeyframeRequest(ssrc uint32)
	// SendCodec names the video codec the room can decode, 0 when nobody can.
	SendCodec(c media.Codec)
	// Demand holds the highest quality receivers ask for, by local SSRC.
	Demand(quality map[uint32]int)
	Limits(l Limits)
	// Epoch reports new encryption keys.
	Epoch()
	Stats(s media.Stats)
	// Closed is the last call. The error is nil after Close.
	Closed(err error)
}

// NopEvents ignores every event. Embed it to handle only some.
type NopEvents struct{}

func (NopEvents) Joined(Member)             {}
func (NopEvents) Left(Member)               {}
func (NopEvents) Speaking(Member, int)      {}
func (NopEvents) Stream(Stream)             {}
func (NopEvents) StreamEnded(uint32)        {}
func (NopEvents) Frame(uint32, media.Frame) {}
func (NopEvents) KeyframeRequest(uint32)    {}
func (NopEvents) SendCodec(media.Codec)     {}
func (NopEvents) Demand(map[uint32]int)     {}
func (NopEvents) Limits(Limits)             {}
func (NopEvents) Epoch()                    {}
func (NopEvents) Stats(media.Stats)         {}
func (NopEvents) Closed(error)              {}
