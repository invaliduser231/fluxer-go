package fluxer

import (
	"context"
	"encoding/json"
)

const opVoiceSignal = 13

// VoiceSignal is the VOICE_SIGNAL dispatch, a signalling message from another connection in a
// peer-to-peer channel or call. From is the connection ID of the sender. Data arrives exactly as it
// was sent.
type VoiceSignal struct {
	GuildID   string          `json:"guild_id,omitempty"`
	ChannelID string          `json:"channel_id"`
	From      string          `json:"from"`
	UserID    string          `json:"user_id"`
	Data      json.RawMessage `json:"data"`
}

// VoiceSignalCommand is the payload of SendVoiceSignal. To is the connection ID from the voice
// state of the receiver. Data must encode to a JSON object. GuildID is empty for a call.
type VoiceSignalCommand struct {
	GuildID   string `json:"guild_id,omitempty"`
	ChannelID string `json:"channel_id"`
	To        string `json:"to"`
	Data      any    `json:"data"`
}

func (VoiceSignal) EventName() string { return "VOICE_SIGNAL" }

func init() { registerEvents(func() Event { return &VoiceSignal{} }) }

// SendVoiceSignal sends a signalling message to another voice connection. Fluxer relays it only
// when both connections have a voice state with P2P in the channel and drops it silently
// otherwise. A connection can send 240 signals in 10 seconds.
func (s *Session) SendVoiceSignal(ctx context.Context, v VoiceSignalCommand) error {
	return s.Send(ctx, opVoiceSignal, v)
}
