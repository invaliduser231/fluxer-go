package fluxer

import "time"

// VoiceState is the voice connection state of one user. An empty ChannelID means the user left.
// E2EECapable reports whether the user's app supports end-to-end encrypted voice, P2P whether the
// connection sends media directly to the other participants and FluxerVoice whether it is in a
// room on the Fluxer voice server. RequestToSpeakTimestamp is set while a stage member has a
// raised hand or an open invite to speak.
type VoiceState struct {
	GuildID                 string     `json:"guild_id,omitempty"`
	ChannelID               string     `json:"channel_id,omitempty"`
	UserID                  string     `json:"user_id"`
	ConnectionID            string     `json:"connection_id,omitempty"`
	SessionID               string     `json:"session_id,omitempty"`
	Member                  *Member    `json:"member,omitempty"`
	Mute                    bool       `json:"mute"`
	Deaf                    bool       `json:"deaf"`
	SelfMute                bool       `json:"self_mute"`
	SelfDeaf                bool       `json:"self_deaf"`
	SelfVideo               bool       `json:"self_video"`
	SelfStream              bool       `json:"self_stream"`
	IsMobile                bool       `json:"is_mobile"`
	Suppress                bool       `json:"suppress"`
	RequestToSpeakTimestamp *time.Time `json:"request_to_speak_timestamp,omitempty"`
	ViewerStreamKeys        []string   `json:"viewer_stream_keys,omitempty"`
	E2EECapable             bool       `json:"e2ee_capable,omitempty"`
	P2P                     bool       `json:"p2p,omitempty"`
	FluxerVoice             bool       `json:"fluxer_voice,omitempty"`
	Version                 int64      `json:"version"`
}

// VoiceStateUpdate is the VOICE_STATE_UPDATE dispatch.
type VoiceStateUpdate struct{ VoiceState }

// VoiceServerUpdate is the VOICE_SERVER_UPDATE dispatch, the grant for one voice connection. It is
// a LiveKit grant unless P2P or FluxerVoice is set. A peer-to-peer grant has ICEServers instead of
// Token and Endpoint. An empty Endpoint on a Fluxer voice grant means the voice server is gone and
// another grant follows.
type VoiceServerUpdate struct {
	Token          string               `json:"token,omitempty"`
	Endpoint       string               `json:"endpoint,omitempty"`
	ConnectionID   string               `json:"connection_id"`
	ChannelID      string               `json:"channel_id"`
	GuildID        string               `json:"guild_id,omitempty"`
	E2EEKey        string               `json:"e2ee_key,omitempty"`
	P2P            bool                 `json:"p2p,omitempty"`
	ICEServers     []ICEServer          `json:"ice_servers,omitempty"`
	Room           string               `json:"room,omitempty"`
	Shard          *int                 `json:"shard,omitempty"`
	FluxerVoice    bool                 `json:"fluxer_voice,omitempty"`
	RegionID       string               `json:"region_id,omitempty"`
	NativeDesktop  bool                 `json:"native_desktop,omitempty"`
	MediaTransport *VoiceMediaTransport `json:"media_transport,omitempty"`
}

// ICEServer lists the STUN URLs of one server in a peer-to-peer grant.
type ICEServer struct {
	URLs []string `json:"urls"`
}

// VoiceMediaTransport tells a client of the Fluxer voice server where to open the QUIC media
// connection. V is 1.
type VoiceMediaTransport struct {
	V                     int                        `json:"v"`
	Hostname              string                     `json:"hostname"`
	QUICPort              int                        `json:"quic_port"`
	QUICTLSAuthentication VoiceQUICTLSAuthentication `json:"quic_tls_authentication"`
}

// Values of VoiceQUICTLSAuthentication.Mode.
const (
	VoiceTLSWebPKI          = "web_pki"
	VoiceTLSCertificateHash = "certificate_hash"
)

// VoiceQUICTLSAuthentication tells how to verify the certificate of the QUIC endpoint. In mode
// VoiceTLSCertificateHash the SHA-256 of the leaf certificate, as lower-case hex, must be one of
// LeafCertificateSHA256s.
type VoiceQUICTLSAuthentication struct {
	Mode                   string   `json:"mode"`
	LeafCertificateSHA256s []string `json:"leaf_certificate_sha256s,omitempty"`
}

func (VoiceStateUpdate) EventName() string  { return "VOICE_STATE_UPDATE" }
func (VoiceServerUpdate) EventName() string { return "VOICE_SERVER_UPDATE" }

func init() {
	registerEvents(
		func() Event { return &VoiceStateUpdate{} }, func() Event { return &VoiceServerUpdate{} },
	)
}
