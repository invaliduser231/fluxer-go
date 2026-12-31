package fluxertest

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/invaliduser231/fluxer-go"
)

type resourceState struct {
	played      map[string][]string
	stages      map[string]fluxer.StageInstance
	voices      map[string]map[string]fluxer.VoiceState
	votes       map[pollKey]map[int][]fluxer.User
	experiments map[string]fluxer.Experiment
}

// SoundboardSounds returns the sounds of a guild including changes made through the API, or the
// default sounds for an empty guildID. SetSoundboardSounds sets both.
func (s *Server) SoundboardSounds(guildID string) []fluxer.SoundboardSound {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.vs.sounds[guildID])
}

// PlayedSounds returns the IDs of the sounds sent to a channel, in order.
func (s *Server) PlayedSounds(channelID string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.rs.played[channelID])
}

func (s *Server) sound(guildID, id string) *fluxer.SoundboardSound {
	list := s.vs.sounds[guildID]
	i := slices.IndexFunc(list, func(sound fluxer.SoundboardSound) bool { return sound.ID == id })
	if i < 0 {
		return nil
	}
	return &list[i]
}

func unknownSound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, fluxer.CodeUnknownSoundboardSound, "Unknown soundboard sound")
}

func (s *Server) soundRoutes() {
	s.rs.played = map[string][]string{}
	list := func(guildID string) []fluxer.SoundboardSound {
		return append([]fluxer.SoundboardSound{}, s.SoundboardSounds(guildID)...)
	}
	s.Handle("GET /v1/soundboard-default-sounds", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, list("")) })
	s.Handle("GET /v1/guilds/{guild}/soundboard-sounds", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"items": list(r.PathValue("guild"))})
	})
	s.Handle("GET /v1/guilds/{guild}/soundboard-sounds/{sound}", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		sound := s.sound(r.PathValue("guild"), r.PathValue("sound"))
		if sound == nil {
			unknownSound(w)
			return
		}
		writeJSON(w, sound)
	})
	s.Handle("POST /v1/guilds/{guild}/soundboard-sounds", func(w http.ResponseWriter, r *http.Request) {
		var body fluxer.NewSoundboardSound
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.mu.Lock()
		defer s.mu.Unlock()
		sound := fluxer.SoundboardSound{
			ID: s.newID(), Name: body.Name, Volume: 1, EmojiID: body.EmojiID, EmojiName: body.EmojiName,
			GuildID: r.PathValue("guild"), Available: true, User: new(s.User),
		}
		if body.Volume != nil {
			sound.Volume = *body.Volume
		}
		if s.vs.sounds == nil {
			s.vs.sounds = map[string][]fluxer.SoundboardSound{}
		}
		s.vs.sounds[sound.GuildID] = append(s.vs.sounds[sound.GuildID], sound)
		writeJSON(w, sound)
	})
	s.Handle("PATCH /v1/guilds/{guild}/soundboard-sounds/{sound}", s.modifySound)
	s.Handle("DELETE /v1/guilds/{guild}/soundboard-sounds/{sound}", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		guild, id := r.PathValue("guild"), r.PathValue("sound")
		if s.sound(guild, id) == nil {
			unknownSound(w)
			return
		}
		s.vs.sounds[guild] = slices.DeleteFunc(s.vs.sounds[guild], func(sound fluxer.SoundboardSound) bool { return sound.ID == id })
		w.WriteHeader(http.StatusNoContent)
	})
	s.Handle("POST /v1/channels/{channel}/send-soundboard-sound", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID string `json:"sound_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.mu.Lock()
		defer s.mu.Unlock()
		for guild := range s.vs.sounds {
			if s.sound(guild, body.ID) != nil {
				channel := r.PathValue("channel")
				s.rs.played[channel] = append(s.rs.played[channel], body.ID)
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		unknownSound(w)
	})
}

func (s *Server) modifySound(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{}
	_ = json.NewDecoder(r.Body).Decode(&body)
	s.mu.Lock()
	defer s.mu.Unlock()
	sound := s.sound(r.PathValue("guild"), r.PathValue("sound"))
	if sound == nil {
		unknownSound(w)
		return
	}
	if name, ok := body["name"].(string); ok {
		sound.Name = name
	}
	if volume, ok := body["volume"]; ok {
		sound.Volume = 1
		if v, ok := volume.(float64); ok {
			sound.Volume = v
		}
	}
	id, hasID := body["emoji_id"]
	name, hasName := body["emoji_name"]
	if hasID || hasName {
		sound.EmojiID, _ = id.(string)
		sound.EmojiName, _ = name.(string)
	}
	writeJSON(w, sound)
}
