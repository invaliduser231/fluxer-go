package fluxer

import (
	"context"
	"net/http"
	"time"
)

// VoiceStateEdit changes the current user's part in a stage. ChannelID is the stage channel and
// always needed. Suppress true moves to the audience, false becomes a speaker or accepts an
// invite. RequestToSpeak raises the hand; a pointer to a zero time sends null, which lowers it or
// accepts an invite. Silent accepts an invite without a MessageStageSpeaker message.
type VoiceStateEdit struct {
	ChannelID      string
	Suppress       *bool
	RequestToSpeak *time.Time
	Silent         bool
}

func (e VoiceStateEdit) body() map[string]any {
	body := map[string]any{"channel_id": e.ChannelID}
	if e.Suppress != nil {
		body["suppress"] = *e.Suppress
	}
	if e.RequestToSpeak != nil {
		body["request_to_speak_timestamp"] = nil
		if !e.RequestToSpeak.IsZero() {
			body["request_to_speak_timestamp"] = e.RequestToSpeak.UTC().Format(time.RFC3339Nano)
		}
	}
	if e.Silent {
		body["silent"] = true
	}
	return body
}

func voiceStatePath(guildID, userID string) string {
	return guildPath(guildID) + "/voice-states/" + userID
}

// VoiceState fetches the voice state of a member. When the member has several connections in the
// guild, it is the one that joined last.
func (c *Client) VoiceState(ctx context.Context, guildID, userID string) (*VoiceState, error) {
	var v VoiceState
	return &v, c.Do(ctx, http.MethodGet, voiceStatePath(guildID, userID), nil, &v)
}

// CurrentVoiceState fetches the client's own voice state in a guild.
func (c *Client) CurrentVoiceState(ctx context.Context, guildID string) (*VoiceState, error) {
	return c.VoiceState(ctx, guildID, "@me")
}

// ModifyCurrentVoiceState applies e to the client's own voice state in a stage.
func (c *Client) ModifyCurrentVoiceState(ctx context.Context, guildID string, e VoiceStateEdit) error {
	return c.Do(ctx, http.MethodPatch, voiceStatePath(guildID, "@me"), e.body(), nil)
}

// SetStageSpeaker invites a member of a stage to speak, or moves them to the audience when
// speaker is false. A bot becomes a speaker at once, everyone else has to accept the invite.
func (c *Client) SetStageSpeaker(ctx context.Context, guildID, channelID, userID string, speaker bool) error {
	body := map[string]any{"channel_id": channelID, "suppress": !speaker}
	return c.Do(ctx, http.MethodPatch, voiceStatePath(guildID, userID), body, nil)
}

// Results of CheckVoiceServer.
const (
	VoiceServerUp      = "up"
	VoiceServerDown    = "down"
	VoiceServerUnknown = "unknown"
)

// CheckVoiceServer asks whether the Fluxer voice server at endpoint is up, for a voice connection
// that cannot resume. connectionID and endpoint come from a VoiceServerUpdate of the last 24 hours
// that names a Fluxer voice server. A server that is VoiceServerDown is no longer used for new
// connections, so joining again leads to another one.
func (c *Client) CheckVoiceServer(ctx context.Context, connectionID, endpoint string) (string, error) {
	var r struct {
		Status string `json:"status"`
	}
	body := map[string]string{"connection_id": connectionID, "endpoint": endpoint}
	err := c.Do(ctx, http.MethodPost, "/voice/fluxer-voice/server-checks", body, &r)
	return r.Status, err
}
