package fluxer

import (
	"context"
	"strings"
)

const (
	opStreamCreate    = 18
	opStreamDelete    = 19
	opStreamWatch     = 20
	opStreamPing      = 21
	opStreamSetPaused = 22
)

// StreamKey names a Go Live stream. A user has at most one stream per channel. GuildID is empty for
// a stream in a call.
type StreamKey struct {
	GuildID   string
	ChannelID string
	OwnerID   string
}

// String returns the key as it is sent to the gateway.
func (k StreamKey) String() string {
	if k.GuildID == "" {
		return "call:" + k.ChannelID + ":" + k.OwnerID
	}
	return "guild:" + k.GuildID + ":" + k.ChannelID + ":" + k.OwnerID
}

// ParseStreamKey splits the stream key of an event. It returns false for any other format.
func ParseStreamKey(s string) (StreamKey, bool) {
	parts := strings.Split(s, ":")
	for _, id := range parts[1:] {
		if _, err := ParseSnowflake(id); err != nil {
			return StreamKey{}, false
		}
	}
	switch {
	case len(parts) == 4 && parts[0] == "guild":
		return StreamKey{GuildID: parts[1], ChannelID: parts[2], OwnerID: parts[3]}, true
	case len(parts) == 3 && parts[0] == "call":
		return StreamKey{ChannelID: parts[1], OwnerID: parts[2]}, true
	}
	return StreamKey{}, false
}

// Stream is the state of a Go Live stream.
type Stream struct {
	StreamKey string   `json:"stream_key"`
	Region    string   `json:"region"`
	ViewerIDs []string `json:"viewer_ids"`
	Paused    bool     `json:"paused"`
}

// StreamCreate is the STREAM_CREATE dispatch, sent when the session starts or begins to watch a
// stream. RTCServerID identifies the media connection of the stream.
type StreamCreate struct {
	Stream
	RTCServerID  string `json:"rtc_server_id"`
	RTCChannelID string `json:"rtc_channel_id"`
}

// StreamServerUpdate is the STREAM_SERVER_UPDATE dispatch, the grant for the media connection of a
// stream. An empty Endpoint means the server is gone: disconnect and call PingStream once the voice
// connection has a new server.
type StreamServerUpdate struct {
	Token     string `json:"token"`
	StreamKey string `json:"stream_key"`
	GuildID   string `json:"guild_id,omitempty"`
	Endpoint  string `json:"endpoint,omitempty"`
}

// StreamUpdate is the STREAM_UPDATE dispatch, sent when the viewers or the pause of a stream change.
type StreamUpdate struct{ Stream }

// Reasons for StreamDelete.Reason.
const (
	StreamEndUserRequested    = "user_requested"
	StreamEndStreamEnded      = "stream_ended"
	StreamEndFull             = "stream_full"
	StreamEndUnauthorized     = "unauthorized"
	StreamEndGuildRateLimited = "safety_guild_rate_limited"
	StreamEndParseFailed      = "parse_failed"
	StreamEndInvalidChannel   = "invalid_channel"
)

// StreamDelete is the STREAM_DELETE dispatch, sent when a stream ended for the session or a stream
// command was refused. Unavailable is set when an outage ended it.
type StreamDelete struct {
	StreamKey   string `json:"stream_key"`
	Reason      string `json:"reason"`
	Unavailable bool   `json:"unavailable,omitempty"`
}

func (StreamCreate) EventName() string       { return "STREAM_CREATE" }
func (StreamServerUpdate) EventName() string { return "STREAM_SERVER_UPDATE" }
func (StreamUpdate) EventName() string       { return "STREAM_UPDATE" }
func (StreamDelete) EventName() string       { return "STREAM_DELETE" }

func init() {
	registerEvents(
		func() Event { return &StreamCreate{} }, func() Event { return &StreamServerUpdate{} },
		func() Event { return &StreamUpdate{} }, func() Event { return &StreamDelete{} },
	)
}

type streamKeyed struct {
	StreamKey string `json:"stream_key"`
	Paused    *bool  `json:"paused,omitempty"`
}

// CreateStream starts the bot's Go Live stream in the voice channel or call the session is connected
// to on the Fluxer voice server. guildID is empty for a call. Fluxer answers with StreamCreate and
// StreamServerUpdate, or with StreamDelete.
//
// The stream commands work only while the instance has the Fluxer voice server on. Otherwise Fluxer
// closes the connection with 4001 and the session resumes. They share a budget of 20 in 10 seconds.
func (s *Session) CreateStream(ctx context.Context, guildID, channelID string) error {
	d := map[string]any{"type": "guild", "guild_id": nullable(guildID), "channel_id": channelID}
	if guildID == "" {
		d["type"] = "call"
	}
	return s.Send(ctx, opStreamCreate, d)
}

// DeleteStream ends the bot's own stream or stops watching another one.
func (s *Session) DeleteStream(ctx context.Context, key StreamKey) error {
	return s.Send(ctx, opStreamDelete, streamKeyed{StreamKey: key.String()})
}

// WatchStream starts watching a stream in the voice channel or call the session is connected to.
func (s *Session) WatchStream(ctx context.Context, key StreamKey) error {
	return s.Send(ctx, opStreamWatch, streamKeyed{StreamKey: key.String()})
}

// PingStream asks for a new StreamServerUpdate of a stream the session owns or watches.
func (s *Session) PingStream(ctx context.Context, key StreamKey) error {
	return s.Send(ctx, opStreamPing, streamKeyed{StreamKey: key.String()})
}

// SetStreamPaused pauses or resumes the bot's own stream.
func (s *Session) SetStreamPaused(ctx context.Context, key StreamKey, paused bool) error {
	return s.Send(ctx, opStreamSetPaused, streamKeyed{StreamKey: key.String(), Paused: &paused})
}
