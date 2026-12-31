package fluxertest

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/invaliduser231/fluxer-go"
)

// Stage returns the live stage of a channel.
func (s *Server) Stage(channelID string) (fluxer.StageInstance, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stage, ok := s.rs.stages[channelID]
	return stage, ok
}

// SetVoiceState sets the voice state the REST routes report for v.UserID in v.GuildID, without
// dispatching an event. An empty ChannelID removes it. Voice connections the bot opens over the
// gateway are known already and win over a state set here.
func (s *Server) SetVoiceState(v fluxer.VoiceState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v.ChannelID == "" {
		delete(s.rs.voices[v.GuildID], v.UserID)
		return
	}
	if s.rs.voices[v.GuildID] == nil {
		s.rs.voices[v.GuildID] = map[string]fluxer.VoiceState{}
	}
	s.rs.voices[v.GuildID][v.UserID] = v
}

// VoiceStateOf returns the voice state of a user including changes made through the REST API.
func (s *Server) VoiceStateOf(guildID, userID string) (fluxer.VoiceState, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, _, ok := s.voice(guildID, userID)
	return v, ok
}

// voice returns the voice state of a user and a function that stores a new version of it. The
// caller holds s.mu.
func (s *Server) voice(guildID, userID string) (fluxer.VoiceState, func(fluxer.VoiceState), bool) {
	for id, v := range s.vs.states {
		if v.GuildID == guildID && v.UserID == userID {
			return v, func(v fluxer.VoiceState) { s.vs.states[id] = v }, true
		}
	}
	v, ok := s.rs.voices[guildID][userID]
	return v, func(v fluxer.VoiceState) { s.rs.voices[guildID][userID] = v }, ok
}

func (s *Server) stageRoutes() {
	s.rs.stages, s.rs.voices = map[string]fluxer.StageInstance{}, map[string]map[string]fluxer.VoiceState{}
	live := func(h func(w http.ResponseWriter, r *http.Request, stage *fluxer.StageInstance)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			defer s.mu.Unlock()
			stage, ok := s.rs.stages[r.PathValue("channel")]
			if !ok {
				writeError(w, http.StatusNotFound, fluxer.CodeUnknownStageInstance, "Unknown stage instance")
				return
			}
			h(w, r, &stage)
		}
	}
	s.Handle("POST /v1/stage-instances", func(w http.ResponseWriter, r *http.Request) {
		var body fluxer.NewStageInstance
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.mu.Lock()
		defer s.mu.Unlock()
		ch, ok := s.Channels[body.ChannelID]
		_, open := s.rs.stages[body.ChannelID]
		switch {
		case !ok:
			writeError(w, http.StatusNotFound, fluxer.CodeUnknownChannel, "Unknown channel")
			return
		case ch.Type != fluxer.ChannelStage:
			writeError(w, http.StatusBadRequest, fluxer.CodeChannelMustBeStage, "Channel must be a stage channel")
			return
		case open:
			writeError(w, http.StatusBadRequest, fluxer.CodeStageAlreadyOpen, "The stage is already open")
			return
		}
		stage := fluxer.StageInstance{
			ID: s.newID(), GuildID: ch.GuildID, ChannelID: ch.ID, Topic: body.Topic,
			PrivacyLevel: fluxer.StageGuildOnly, DiscoverableDisabled: true,
		}
		s.rs.stages[ch.ID] = stage
		writeJSON(w, stage)
	})
	s.Handle("GET /v1/stage-instances/{channel}", live(func(w http.ResponseWriter, r *http.Request, stage *fluxer.StageInstance) {
		writeJSON(w, stage)
	}))
	s.Handle("PATCH /v1/stage-instances/{channel}", live(func(w http.ResponseWriter, r *http.Request, stage *fluxer.StageInstance) {
		var body fluxer.StageInstanceEdit
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Topic != nil {
			stage.Topic = *body.Topic
		}
		s.rs.stages[stage.ChannelID] = *stage
		writeJSON(w, stage)
	}))
	s.Handle("DELETE /v1/stage-instances/{channel}", live(func(w http.ResponseWriter, r *http.Request, stage *fluxer.StageInstance) {
		delete(s.rs.stages, stage.ChannelID)
		w.WriteHeader(http.StatusNoContent)
	}))
	s.Handle("GET /v1/guilds/{guild}/voice-states/{user}", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		v, _, ok := s.voice(r.PathValue("guild"), s.userID(r))
		if !ok {
			writeError(w, http.StatusNotFound, fluxer.CodeUnknownVoiceState, "Unknown voice state")
			return
		}
		writeJSON(w, v)
	})
	s.Handle("PATCH /v1/guilds/{guild}/voice-states/{user}", s.modifyVoiceState)
}

// userID resolves @me in the user part of a path. The caller holds s.mu.
func (s *Server) userID(r *http.Request) string {
	if id := r.PathValue("user"); id != "@me" {
		return id
	}
	return s.User.ID
}

func (s *Server) modifyVoiceState(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ChannelID string          `json:"channel_id"`
		Suppress  *bool           `json:"suppress"`
		Request   json.RawMessage `json:"request_to_speak_timestamp"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	s.mu.Lock()
	defer s.mu.Unlock()
	v, store, ok := s.voice(r.PathValue("guild"), s.userID(r))
	if !ok || v.ChannelID != body.ChannelID {
		writeError(w, http.StatusBadRequest, fluxer.CodeUserNotInStage, "This user is not in the stage")
		return
	}
	if body.Request != nil {
		v.RequestToSpeakTimestamp = nil
		var at *time.Time
		if json.Unmarshal(body.Request, &at) == nil && at != nil {
			v.RequestToSpeakTimestamp = at
		}
	}
	if body.Suppress != nil {
		v.Suppress = *body.Suppress
		v.RequestToSpeakTimestamp = nil
	}
	store(v)
	w.WriteHeader(http.StatusNoContent)
}
