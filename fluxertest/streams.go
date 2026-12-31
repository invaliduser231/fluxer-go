package fluxertest

import (
	"encoding/json"
	"slices"

	"github.com/invaliduser231/fluxer-go"
)

// AddStream starts a Go Live stream of another user that the bot can watch.
func (s *Server) AddStream(key fluxer.StreamKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.putStream(key)
}

func (s *Server) putStream(key fluxer.StreamKey) *fluxer.Stream {
	if s.vs.streams == nil {
		s.vs.streams = map[fluxer.StreamKey]*fluxer.Stream{}
	}
	st := &fluxer.Stream{StreamKey: key.String(), Region: "test", ViewerIDs: []string{}}
	s.vs.streams[key] = st
	return st
}

// Streams returns the running Go Live streams.
func (s *Server) Streams() []fluxer.Stream {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []fluxer.Stream{}
	for _, st := range s.vs.streams {
		cp := *st
		cp.ViewerIDs = slices.Clone(st.ViewerIDs)
		out = append(out, cp)
	}
	return out
}

func (s *Server) inVoice(guildID, channelID string) bool {
	for _, v := range s.vs.states {
		if v.GuildID == guildID && v.ChannelID == channelID && v.FluxerVoice {
			return true
		}
	}
	return false
}

func (s *Server) setSelfStream(channelID string, on bool) []fluxer.VoiceState {
	var changed []fluxer.VoiceState
	for id, v := range s.vs.states {
		if v.ChannelID == channelID && v.SelfStream != on {
			v.SelfStream = on
			v.Version++
			s.vs.states[id] = v
			changed = append(changed, v)
		}
	}
	return changed
}

func (s *Server) streamCommand(sess *session, op int, d json.RawMessage) bool {
	var cmd struct {
		StreamKey string `json:"stream_key"`
		GuildID   string `json:"guild_id"`
		ChannelID string `json:"channel_id"`
		Paused    bool   `json:"paused"`
	}
	_ = json.Unmarshal(d, &cmd)
	var events []fluxer.Event
	s.mu.Lock()
	on := s.vs.fluxer
	key, ok := fluxer.ParseStreamKey(cmd.StreamKey)
	if op == 18 {
		key, ok = fluxer.StreamKey{GuildID: cmd.GuildID, ChannelID: cmd.ChannelID, OwnerID: s.User.ID}, true
	}
	own := key.OwnerID == s.User.ID
	st := s.vs.streams[key]
	refuse := func(reason string) {
		events = append(events, fluxer.StreamDelete{StreamKey: cmd.StreamKey, Reason: reason})
	}
	if op == 18 {
		cmd.StreamKey = key.String()
	}
	server := fluxer.StreamServerUpdate{
		Token: "stream-token-" + cmd.StreamKey, StreamKey: cmd.StreamKey, GuildID: key.GuildID, Endpoint: "wss://stream.fluxer.invalid",
	}
	switch {
	case !on:
	case !ok:
		refuse(fluxer.StreamEndParseFailed)
	case !s.inVoice(key.GuildID, key.ChannelID) || op != 18 && st == nil || op == 22 && !own:
		refuse(fluxer.StreamEndUnauthorized)
	case op == 18 || op == 20:
		if op == 18 {
			st = s.putStream(key)
			for _, v := range s.setSelfStream(key.ChannelID, true) {
				events = append(events, fluxer.VoiceStateUpdate{VoiceState: v})
			}
		} else if !slices.Contains(st.ViewerIDs, s.User.ID) {
			st.ViewerIDs = append(st.ViewerIDs, s.User.ID)
		}
		events = append(events, fluxer.StreamCreate{Stream: *st, RTCServerID: "900" + key.OwnerID, RTCChannelID: key.ChannelID}, server)
	case op == 19:
		if own {
			delete(s.vs.streams, key)
			for _, v := range s.setSelfStream(key.ChannelID, false) {
				events = append(events, fluxer.VoiceStateUpdate{VoiceState: v})
			}
		} else {
			st.ViewerIDs = slices.DeleteFunc(slices.Clone(st.ViewerIDs), func(id string) bool { return id == s.User.ID })
		}
		refuse(fluxer.StreamEndUserRequested)
	case op == 21:
		events = append(events, server)
	case op == 22:
		st.Paused = cmd.Paused
		events = append(events, fluxer.StreamUpdate{Stream: *st})
	}
	s.mu.Unlock()
	for _, e := range events {
		s.dispatchTo(sess, e.EventName(), e)
	}
	return on
}
