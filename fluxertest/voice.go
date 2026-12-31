package fluxertest

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/invaliduser231/fluxer-go"
)

type voiceState struct {
	endpoint string
	refuse   string
	queue    time.Duration
	fluxer   bool
	edit     func(*fluxer.VoiceServerUpdate)
	states   map[string]fluxer.VoiceState
	streams  map[fluxer.StreamKey]*fluxer.Stream
	sounds   map[string][]fluxer.SoundboardSound
	next     int
	grants   int
}

// SetVoiceEndpoint sets the endpoint sent in VOICE_SERVER_UPDATE. The default is
// wss://voice.fluxer.invalid.
func (s *Server) SetVoiceEndpoint(url string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.vs.endpoint = url
}

// SetFluxerVoice moves voice to the fake Fluxer voice server or back to LiveKit. While it is on, a
// join without VoiceStateCommand.FluxerVoice is refused, grants and voice states carry
// fluxer_voice, and the Go Live stream commands work. While it is off, stream commands close the
// connection with 4001.
func (s *Server) SetFluxerVoice(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.vs.fluxer = on
}

// EditVoiceGrants sets a function that may change every VOICE_SERVER_UPDATE before it is sent, for
// example to add an E2EEKey or a MediaTransport. It runs while the server is locked and must not
// call it.
func (s *Server) EditVoiceGrants(fn func(*fluxer.VoiceServerUpdate)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.vs.edit = fn
}

// RefuseNextVoice makes the server answer the next voice state command with a
// gateway error carrying code instead of applying it.
func (s *Server) RefuseNextVoice(code string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.vs.refuse = code
}

// QueueNextVoice makes the server answer the next voice state command with VOICE_JOIN_QUEUED, as
// Fluxer does for a stage that many people join at once.
func (s *Server) QueueNextVoice(retryAfter time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.vs.queue = retryAfter
}

// VoiceStates returns the bot's current voice states sorted by connection ID.
func (s *Server) VoiceStates() []fluxer.VoiceState {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []fluxer.VoiceState{}
	for _, v := range s.vs.states {
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b fluxer.VoiceState) int { return strings.Compare(a.ConnectionID, b.ConnectionID) })
	return out
}

// RenewVoiceGrants sends a new grant with a new token for every voice connection of the bot, as
// Fluxer does after a region change.
func (s *Server) RenewVoiceGrants() { s.sendGrants(false) }

// LoseVoiceServer sends a grant without an endpoint for every voice connection of the bot, as Fluxer
// does when a Fluxer voice server goes away. RenewVoiceGrants brings the connections back.
func (s *Server) LoseVoiceServer() { s.sendGrants(true) }

func (s *Server) sendGrants(lost bool) {
	for _, state := range s.VoiceStates() {
		s.mu.Lock()
		sess := s.gw.sessions[state.SessionID]
		grant := s.grant(state)
		s.mu.Unlock()
		if sess == nil {
			continue
		}
		if lost {
			grant = fluxer.VoiceServerUpdate{
				FluxerVoice: true, ConnectionID: state.ConnectionID, ChannelID: state.ChannelID, GuildID: state.GuildID,
			}
		}
		s.dispatchTo(sess, "VOICE_SERVER_UPDATE", grant)
	}
}

func (s *Server) grant(v fluxer.VoiceState) fluxer.VoiceServerUpdate {
	token := "voice-token-" + v.ConnectionID
	if s.vs.grants++; s.vs.grants > 1 {
		token += "-" + strconv.Itoa(s.vs.grants)
	}
	g := fluxer.VoiceServerUpdate{
		Token: token, Endpoint: cmp.Or(s.vs.endpoint, "wss://voice.fluxer.invalid"),
		ConnectionID: v.ConnectionID, ChannelID: v.ChannelID, GuildID: v.GuildID, FluxerVoice: v.FluxerVoice,
	}
	if v.FluxerVoice {
		g.RegionID = "test"
	}
	if s.vs.edit != nil {
		s.vs.edit(&g)
	}
	return g
}

func (s *Server) voiceCommand(c *conn, sess *session, d json.RawMessage) {
	var cmd struct {
		GuildID      string `json:"guild_id"`
		ChannelID    string `json:"channel_id"`
		ConnectionID string `json:"connection_id"`
		SelfMute     bool   `json:"self_mute"`
		SelfDeaf     bool   `json:"self_deaf"`
		SelfVideo    bool   `json:"self_video"`
		IsMobile     bool   `json:"is_mobile"`
		FluxerVoice  bool   `json:"fluxer_voice"`
	}
	_ = json.Unmarshal(d, &cmd)
	s.mu.Lock()
	if s.vs.states == nil {
		s.vs.states = map[string]fluxer.VoiceState{}
	}
	refusal := fluxer.GatewayError{Code: s.vs.refuse, Message: "refused"}
	if refusal.Code == "" && s.vs.fluxer && cmd.ChannelID != "" && !cmd.FluxerVoice {
		refusal.Code, refusal.FluxerVoice = fluxer.VoiceE2EERequired, true
	}
	queue := s.vs.queue
	if refusal.Code != "" || queue > 0 {
		s.vs.refuse, s.vs.queue = "", 0
		s.mu.Unlock()
		if refusal.Code != "" {
			c.send(map[string]any{"op": 12, "d": refusal})
			return
		}
		s.dispatchTo(sess, "VOICE_JOIN_QUEUED", fluxer.VoiceJoinQueued{
			GuildID: cmd.GuildID, ChannelID: cmd.ChannelID, RetryAfterMS: queue.Milliseconds(),
		})
		return
	}
	id := cmd.ConnectionID
	if id == "" && cmd.ChannelID != "" {
		s.vs.next++
		id = "conn-" + strconv.Itoa(s.vs.next)
	}
	old := s.vs.states[id]
	state := fluxer.VoiceState{
		GuildID: cmd.GuildID, ChannelID: cmd.ChannelID, UserID: s.User.ID, ConnectionID: id, SessionID: sess.id,
		SelfMute: cmd.SelfMute, SelfDeaf: cmd.SelfDeaf, SelfVideo: cmd.SelfVideo, SelfStream: old.SelfStream, IsMobile: cmd.IsMobile,
		Suppress: s.Channels[cmd.ChannelID].Type == fluxer.ChannelStage, E2EECapable: sess.e2ee, FluxerVoice: s.vs.fluxer,
		Version: old.Version + 1,
	}
	var grant *fluxer.VoiceServerUpdate
	if state.ChannelID == "" {
		delete(s.vs.states, id)
	} else {
		if old.ChannelID != state.ChannelID {
			g := s.grant(state)
			grant = &g
		}
		s.vs.states[id] = state
	}
	s.mu.Unlock()
	s.dispatchTo(sess, "VOICE_STATE_UPDATE", state)
	if grant != nil {
		s.dispatchTo(sess, "VOICE_SERVER_UPDATE", *grant)
	}
}
