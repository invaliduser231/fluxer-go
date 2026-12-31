package fluxervoice

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/invaliduser231/fluxer-go/voice/internal/media"
)

const (
	opIdentify           = 0
	opSelectProtocol     = 1
	opReady              = 2
	opHeartbeat          = 3
	opSessionDescription = 4
	opSpeaking           = 5
	opHeartbeatACK       = 6
	opResume             = 7
	opHello              = 8
	opResumed            = 9
	opClientsConnect     = 11
	opVideo              = 12
	opClientDisconnect   = 13
	opSessionUpdate      = 14
	opSinkWants          = 15
	opClientPlatform     = 20
	opPrepareTransition  = 21
	opExecuteTransition  = 22
	opTransitionReady    = 23
	opPrepareEpoch       = 24
	opExternalSender     = 25
	opKeyPackage         = 26
	opProposals          = 27
	opCommitWelcome      = 28
	opAnnounceCommit     = 29
	opWelcome            = 30
	opInvalidCommit      = 31
	opNoRoute            = 32
	opMediaLimits        = 39
	opLimitsACK          = 40
	opCommitChunk        = 48
)

const (
	clientFrameMax    = 262_144
	serverFrameMax    = 4_194_304
	commitChunkMax    = clientFrameMax - 6
	transportMode     = "aead_quic_tls13"
	daveVersion       = 2
	qosVersion        = 2
	featureSource     = "video.source.v1"
	sourceScreen      = "screen"
	statusUnsupported = 4017
)

// Speaking flags of Speaking.Flags.
const (
	SpeakingVoice      = 1 << 0
	SpeakingSoundshare = 1 << 1
	SpeakingPriority   = 1 << 2
)

// CloseError is the code and reason the voice server closed the signalling connection with.
type CloseError struct {
	Code   int
	Reason string
}

// Error returns the code and reason.
func (e *CloseError) Error() string {
	return fmt.Sprintf("voice: voice server closed with %d: %s", e.Code, e.Reason)
}

// Rejoin reports whether the main gateway can hand out a grant that works after this close. The
// other codes mean that the connection was removed or refused.
func (e *CloseError) Rejoin() bool {
	switch e.Code {
	case 4006, 4009, 4013, 4015, 4024, 4025:
		return true
	case 4014:
		return e.Reason == "session_expired"
	}
	return e.Code < 4000
}

var errNotResumable = []string{
	"node_full", "outbound_encoding_failed", "voice_server_draining", "voice_server_unavailable", "voice_ssrc_clash",
}

func resumable(err error) bool {
	if _, ok := errors.AsType[*MediaError](err); ok {
		return false
	}
	var ce *CloseError
	if !errors.As(err, &ce) {
		return true
	}
	switch ce.Code {
	case 4009:
		return ce.Reason == "session_timeout"
	case 4013:
		return true
	case 4015:
		return !slices.Contains(errNotResumable, ce.Reason)
	}
	return ce.Code < 4000 && ce.Code != 1000
}

type tlsAuth struct {
	Mode   string   `json:"mode"`
	SHA256 []string `json:"leaf_certificate_sha256s"`
}

// Resolution is the size limit of a video layer.
type Resolution struct {
	Type   string `json:"type"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// Layer is one video layer, as offered in Identify, assigned in Ready and described in Video.
type Layer struct {
	Type          string      `json:"type"`
	Source        string      `json:"source,omitempty"`
	RID           string      `json:"rid"`
	SSRC          uint32      `json:"ssrc,omitempty"`
	RTXSSRC       uint32      `json:"rtx_ssrc,omitempty"`
	Quality       int         `json:"quality"`
	Active        bool        `json:"active"`
	MaxBitrate    int         `json:"max_bitrate,omitempty"`
	MaxFramerate  int         `json:"max_framerate,omitempty"`
	MaxResolution *Resolution `json:"max_resolution,omitempty"`
}

type readyPayload struct {
	SSRC         uint32  `json:"ssrc"`
	IP           string  `json:"ip"`
	Port         int     `json:"port"`
	Streams      []Layer `json:"streams"`
	ConnectToken []byte  `json:"connect_token"`
	Hostname     string  `json:"hostname"`
	Auth         tlsAuth `json:"quic_tls_authentication"`
	QoSLimits    int     `json:"qos_limits"`
}

func (r readyPayload) transport() media.TransportConfig {
	host := r.Hostname
	if host == "" {
		host = r.IP
	}
	return media.TransportConfig{
		Host: r.IP, ServerName: host, Port: r.Port, Token: r.ConnectToken,
		Auth: media.Auth{Mode: r.Auth.Mode, LeafSHA256: r.Auth.SHA256},
	}
}

type descriptionPayload struct {
	AudioCodec         string `json:"audio_codec"`
	VideoCodec         string `json:"video_codec"`
	BackupVideoCodec   string `json:"backup_video_codec"`
	BackupVideoQuality int    `json:"backup_video_quality"`
	MediaSessionID     uint64 `json:"media_session_id,string"`
	DAVEVersion        int    `json:"dave_protocol_version"`
}

type codecOffer struct {
	Name           string `json:"name"`
	Type           string `json:"type"`
	Priority       int    `json:"priority"`
	PayloadType    uint8  `json:"payload_type"`
	RTXPayloadType uint8  `json:"rtx_payload_type,omitempty"`
	Encode         *bool  `json:"encode,omitempty"`
	Decode         *bool  `json:"decode,omitempty"`
}

var videoPayloadTypes = map[media.Codec]uint8{
	media.AV1: 101, media.H265: 103, media.H264: 105, media.VP8: 107, media.VP9: 109,
}

func offers(codecs []VideoCodec) ([]codecOffer, []media.CodecParameters) {
	list := []codecOffer{{Name: "opus", Type: "audio", Priority: 1000, PayloadType: 120}}
	params := []media.CodecParameters{{Codec: media.Opus, PayloadType: 120}}
	for i, c := range codecs {
		pt := videoPayloadTypes[c.Codec]
		if pt == 0 || !c.Encode && !c.Decode {
			continue
		}
		list = append(list, codecOffer{
			Name: c.Codec.String(), Type: "video", Priority: 1000 * (i + 1),
			PayloadType: pt, RTXPayloadType: pt + 1, Encode: &c.Encode, Decode: &c.Decode,
		})
		params = append(params, media.CodecParameters{Codec: c.Codec, PayloadType: pt, RTXPayloadType: pt + 1})
	}
	return list, params
}

// hasClaim looks for a claim in the connect token. The token decides which extensions the server
// can negotiate; its contents are not used for anything else.
func hasClaim(token, name string) bool {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	var claims map[string]json.RawMessage
	if json.Unmarshal(body, &claims) != nil {
		return false
	}
	v, ok := claims[name]
	return ok && string(v) != "null"
}
