package fluxer

import (
	"context"
	"encoding/json"
	"net/http"
)

const opVoiceStateUpdate = 4

// Codes Fluxer reports in GatewayError.Code when it refuses a voice join or update.
// VoiceE2EERequired has two causes, which GatewayError.FluxerVoice tells apart.
const (
	VoicePermissionDenied            = "VOICE_PERMISSION_DENIED"
	VoiceMemberTimedOut              = "VOICE_MEMBER_TIMED_OUT"
	VoiceChannelFull                 = "VOICE_CHANNEL_FULL"
	VoiceConnectionLimitReached      = "VOICE_CONNECTION_LIMIT_REACHED"
	VoiceCameraUserLimit             = "VOICE_CAMERA_USER_LIMIT"
	VoiceUnclaimedAccount            = "VOICE_UNCLAIMED_ACCOUNT"
	VoiceAccountVerificationRequired = "VOICE_ACCOUNT_VERIFICATION_REQUIRED"
	VoiceAgeRestricted               = "VOICE_AGE_RESTRICTED"
	VoiceE2EERequired                = "VOICE_E2EE_REQUIRED"
	VoiceEngineUnavailable           = "VOICE_ENGINE_UNAVAILABLE"
	VoiceNotConfigured               = "VOICE_NOT_CONFIGURED"
	VoiceP2PConsentRequired          = "VOICE_P2P_CONSENT_REQUIRED"
	VoiceP2PUnavailable              = "VOICE_P2P_UNAVAILABLE"
	VoiceP2PNativeRequired           = "VOICE_P2P_NATIVE_REQUIRED"
	VoiceTokenFailed                 = "VOICE_TOKEN_FAILED"
	StageFull                        = "STAGE_FULL"
	StageClientUnsupported           = "STAGE_CLIENT_UNSUPPORTED"
	StageChannelsUnavailable         = "STAGE_CHANNELS_UNAVAILABLE"
)

// VoiceStateCommand joins, moves or leaves voice through UpdateVoiceState. An empty ChannelID is
// sent as null and leaves voice, an empty GuildID is sent as null for calls outside a guild. The
// fields from ConnectionID on are sent only when set.
type VoiceStateCommand struct {
	GuildID    string
	ChannelID  string
	SelfMute   bool
	SelfDeaf   bool
	SelfVideo  bool
	SelfStream bool
	// ConnectionID names the voice connection to update or move. Without it a ChannelID opens a new
	// connection.
	ConnectionID string
	IsMobile     bool
	// FluxerVoice tells Fluxer that this connection can join a room on the Fluxer voice server.
	// Without it Fluxer refuses such rooms with VoiceE2EERequired.
	FluxerVoice bool
	// P2P true agrees to peer-to-peer media for a new connection. False on an existing one moves the
	// whole channel or call to LiveKit.
	P2P *bool
	// ViewerStreamKeys replaces the stream keys this connection watches on LiveKit. Nil keeps the
	// current list and an empty slice clears it.
	ViewerStreamKeys []string
	// Latitude and Longitude are decimal numbers used to pick the voice region. Fluxer ignores one
	// without the other.
	Latitude  string
	Longitude string
}

// MarshalJSON encodes an empty GuildID or ChannelID as null and leaves out unset optional fields.
func (v VoiceStateCommand) MarshalJSON() ([]byte, error) {
	d := map[string]any{
		"guild_id":    nullable(v.GuildID),
		"channel_id":  nullable(v.ChannelID),
		"self_mute":   v.SelfMute,
		"self_deaf":   v.SelfDeaf,
		"self_video":  v.SelfVideo,
		"self_stream": v.SelfStream,
	}
	for key, value := range map[string]string{
		"connection_id": v.ConnectionID, "latitude": v.Latitude, "longitude": v.Longitude,
	} {
		if value != "" {
			d[key] = value
		}
	}
	if v.IsMobile {
		d["is_mobile"] = true
	}
	if v.FluxerVoice {
		d["fluxer_voice"] = true
	}
	if v.P2P != nil {
		d["p2p"] = *v.P2P
	}
	if v.ViewerStreamKeys != nil {
		d["viewer_stream_keys"] = v.ViewerStreamKeys
	}
	return json.Marshal(d)
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// GatewayError is the payload of a gateway error (op 12), which Session passes to Handler as
// GATEWAY_ERROR. It is both an Event and an error. FluxerVoice is set when a voice join needs
// VoiceStateCommand.FluxerVoice.
type GatewayError struct {
	Code        string `json:"code"`
	Message     string `json:"message"`
	FluxerVoice bool   `json:"fluxer_voice,omitempty"`
}

func (GatewayError) EventName() string { return "GATEWAY_ERROR" }

// Error returns the code and message.
func (e *GatewayError) Error() string { return "fluxer: gateway refused: " + e.Code + ": " + e.Message }

func init() {
	registerEvents(func() Event { return &GatewayError{} })
}

// UpdateVoiceState sends a voice state update. Fluxer reports a refusal as a GATEWAY_ERROR
// dispatch, for example with VoiceChannelFull.
func (s *Session) UpdateVoiceState(ctx context.Context, v VoiceStateCommand) error {
	return s.Send(ctx, opVoiceStateUpdate, v)
}

// MoveMember moves a member who is in voice to another voice channel.
func (c *Client) MoveMember(ctx context.Context, guildID, userID, channelID string) (*Member, error) {
	return c.ModifyMember(ctx, guildID, userID, MemberEdit{ChannelID: &channelID})
}

// DisconnectMember removes a member from voice by setting their voice channel to null.
func (c *Client) DisconnectMember(ctx context.Context, guildID, userID string) (*Member, error) {
	body := map[string]any{"channel_id": nil}
	var m Member
	return &m, c.Do(ctx, http.MethodPatch, membersPath(guildID)+"/"+userID, body, &m)
}
