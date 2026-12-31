// Package voicelab mints connect tokens for a Fluxer voice server that runs for tests and
// speaks just enough signalling to reach the media transport.
//
// Tests run against a small fake in this package unless FLUXER_VOICE_LAB holds the signalling URL of
// a real server. The key and secret default to labkey and labsecretlabsecretlabsecretlabsecret and can be set
// with FLUXER_VOICE_LAB_KEY and FLUXER_VOICE_LAB_SECRET.
package voicelab

import (
	"cmp"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"strconv"
	"testing"
	"time"
)

// Lab is a voice server for tests.
type Lab struct {
	Endpoint string
	Real     bool
	key      string
	secret   string
}

// Open returns the server named by FLUXER_VOICE_LAB, or a fake that lives as long as the test.
func Open(t testing.TB) *Lab {
	t.Helper()
	endpoint := os.Getenv("FLUXER_VOICE_LAB")
	fake := endpoint == ""
	if fake {
		endpoint = newFake(t).endpoint()
	}
	return &Lab{
		Endpoint: endpoint, Real: !fake,
		key:    cmp.Or(os.Getenv("FLUXER_VOICE_LAB_KEY"), "labkey"),
		secret: cmp.Or(os.Getenv("FLUXER_VOICE_LAB_SECRET"), "labsecretlabsecretlabsecretlabsecret"),
	}
}

// Member is one voice connection the lab mints a token for. GuildID is empty for a call. Stream
// is the snowflake of a Go Live stream together with Owner, its publisher. Stage joins a stage
// channel, as a speaker with Speaker set. Listen takes away every publishing grant.
type Member struct {
	GuildID      string
	ChannelID    string
	UserID       string
	ConnectionID string
	Stage        bool
	Speaker      bool
	Listen       bool
	Priority     bool
	Stream       string
	Owner        string
	QoS          map[string]any
	// EarlyMedia and EarlyToken are the binding and the token of an Early Client Setup, which
	// Identify repeats.
	EarlyMedia []byte
	EarlyToken string
	Migrate    map[string]any
}

// ServerID is the server_id a member identifies with.
func (m Member) ServerID() string {
	switch {
	case m.Stream != "" && m.GuildID != "":
		return "guild:" + m.GuildID + ":" + m.ChannelID + ":" + m.Owner
	case m.Stream != "":
		return "call:" + m.ChannelID + ":" + m.Owner
	}
	return cmp.Or(m.GuildID, m.ChannelID)
}

func (m Member) room() string {
	switch {
	case m.Stream != "":
		return "stream_" + m.Stream
	case m.GuildID != "":
		return "guild_" + m.GuildID + "_channel_" + m.ChannelID
	}
	return "dm_channel_" + m.ChannelID
}

func (m Member) kind() string {
	switch {
	case m.Stream != "":
		return "stream"
	case m.GuildID != "":
		return "guild"
	}
	return "call"
}

func (m Member) metadata() string {
	d := map[string]string{"user_id": m.UserID, "channel_id": m.ChannelID, "connection_id": m.ConnectionID}
	if m.GuildID != "" {
		d["guild_id"] = m.GuildID
	} else {
		d["dm_call"] = "true"
	}
	if m.Stage {
		d["stage_role"], d["room"] = "audience", m.room()
		if m.Speaker {
			d["stage_role"] = "speaker"
		}
	}
	out, _ := json.Marshal(d)
	return string(out)
}

// Token signs a connect token for m that is valid for ten minutes.
func (l *Lab) Token(m Member) string {
	now := time.Now()
	owner := m.Stream == "" || m.Owner == m.UserID
	publish := !m.Listen && owner && (!m.Stage || m.Speaker)
	claims := map[string]any{
		"aud": "fluxer-voice-connect", "authorized_us": now.UnixMicro(),
		"cid": m.ChannelID, "conn": m.ConnectionID, "deaf": false, "entity_key": m.ServerID(),
		"exp": now.Unix() + 600, "iat": now.Unix(), "nbf": now.Unix(), "iss": l.key, "jti": nonce(),
		"grants": map[string]bool{
			"speak": publish, "stream": publish, "video": publish, "subscribe": true, "priority_speaker": m.Priority,
		},
		"kind": m.kind(),
		"media_caps": map[string]int{
			"camera_max_framerate": 60, "camera_max_height": 1080, "screen_max_bitrate_bps": 50_000_000,
			"screen_max_framerate": 120, "screen_max_height": 2160,
		},
		"metadata": m.metadata(), "mute": false, "room": m.room(),
		"sub": "user_" + m.UserID + "_" + m.ConnectionID, "uid": m.UserID,
	}
	if m.QoS != nil {
		claims["qos"] = m.QoS
	}
	if m.Migrate != nil {
		claims["mig"] = m.Migrate
	}
	return l.sign(claims)
}

func (l *Lab) sign(claims any) string {
	head, _ := json.Marshal(map[string]string{"alg": "HS256", "kid": l.key, "typ": "JWT"})
	body, _ := json.Marshal(claims)
	msg := base64.RawURLEncoding.EncodeToString(head) + "." + base64.RawURLEncoding.EncodeToString(body)
	mac := hmac.New(sha256.New, []byte(l.secret))
	mac.Write([]byte(msg))
	return msg + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func nonce() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// OpenReal returns the server named by FLUXER_VOICE_LAB and skips the test without one, for what the
// fake does not do.
func OpenReal(t testing.TB) *Lab {
	t.Helper()
	if os.Getenv("FLUXER_VOICE_LAB") == "" {
		t.Skip("FLUXER_VOICE_LAB is not set")
	}
	return Open(t)
}

// ID returns a random snowflake, so that tests do not share rooms.
func ID() string {
	b := make([]byte, 7)
	_, _ = rand.Read(b)
	var n uint64 = 1
	for _, v := range b {
		n = n<<8 | uint64(v)
	}
	return strconv.FormatUint(n, 10)
}
