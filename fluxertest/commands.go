package fluxertest

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/invaliduser231/fluxer-go"
)

func (s *Server) command(c *conn, op int, d json.RawMessage) bool {
	s.mu.Lock()
	s.gw.stats.Commands = append(s.gw.stats.Commands, Command{Op: op, D: append(json.RawMessage(nil), d...)})
	sess := c.sess
	s.mu.Unlock()
	switch op {
	case 4:
		s.voiceCommand(c, sess, d)
	case 3, 13, 14:
	case 8:
		var r fluxer.RequestMembers
		_ = json.Unmarshal(d, &r)
		s.dispatchTo(sess, "GUILD_MEMBERS_CHUNK", s.membersChunk(r))
	case 15:
		var r struct {
			GuildIDs []string `json:"guild_ids"`
			Nonce    string   `json:"nonce"`
		}
		_ = json.Unmarshal(d, &r)
		counts := []fluxer.GuildCount{}
		s.mu.Lock()
		for _, id := range r.GuildIDs {
			if _, ok := s.gs.guilds[id]; ok {
				counts = append(counts, fluxer.GuildCount{GuildID: id, MemberCount: len(s.gs.members[id]), OnlineCount: 1})
			}
		}
		s.mu.Unlock()
		s.dispatchTo(sess, "GUILD_COUNTS_UPDATE", fluxer.GuildCountsUpdate{Counts: counts, Nonce: r.Nonce})
	case 16:
		s.channelCounts(sess, d)
	case 18, 19, 20, 21, 22:
		return s.streamCommand(sess, op, d)
	case 28:
		s.forumUnreads(sess, d)
	case 31:
		return s.soundboardSounds(sess, d)
	default:
		return false
	}
	return true
}

func (s *Server) channelCounts(sess *session, d json.RawMessage) {
	var r struct {
		GuildID    string   `json:"guild_id"`
		ChannelIDs []string `json:"channel_ids"`
		Nonce      string   `json:"nonce"`
	}
	_ = json.Unmarshal(d, &r)
	counts := []fluxer.ChannelMemberCount{}
	s.mu.Lock()
	for _, id := range r.ChannelIDs {
		ch, ok := s.Channels[id]
		if !ok || ch.GuildID != r.GuildID || ch.IsThread() {
			continue
		}
		n := fluxer.ChannelMemberCount{GuildID: r.GuildID, ChannelID: id, MemberCount: len(s.gs.members[r.GuildID]), OnlineCount: 1}
		if ch.Type == fluxer.ChannelStage {
			n.ListenerCount = new(int)
		}
		counts = append(counts, n)
	}
	s.mu.Unlock()
	s.dispatchTo(sess, "CHANNEL_MEMBER_COUNTS_UPDATE", fluxer.ChannelMemberCountsUpdate{Counts: counts, Nonce: r.Nonce})
}

func (s *Server) forumUnreads(sess *session, d json.RawMessage) {
	var r fluxer.ForumUnreadsRequest
	_ = json.Unmarshal(d, &r)
	out := fluxer.ForumUnreads{GuildID: r.GuildID, ChannelID: r.ChannelID, Threads: []fluxer.ForumUnread{}}
	s.mu.Lock()
	for _, t := range r.Threads {
		if s.Channels[t.ThreadID].ParentID != r.ChannelID {
			continue
		}
		u := fluxer.ForumUnread{ThreadID: t.ThreadID, Missing: t.AckMessageID == ""}
		for _, m := range s.messages[t.ThreadID] {
			if !u.Missing && u.Count < 25 && compareIDs(m.ID, t.AckMessageID) > 0 {
				u.Count++
			}
		}
		out.Threads = append(out.Threads, u)
	}
	s.mu.Unlock()
	s.dispatchTo(sess, "FORUM_UNREADS", out)
}

// SetSoundboardSounds sets the soundboard sounds of a guild and turns the soundboard on, so that
// Session.RequestSoundboardSounds gets an answer. Until the first call the server closes the
// connection with 4001, like an instance without a soundboard.
func (s *Server) SetSoundboardSounds(guildID string, sounds ...fluxer.SoundboardSound) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.vs.sounds == nil {
		s.vs.sounds = map[string][]fluxer.SoundboardSound{}
	}
	s.vs.sounds[guildID] = slices.Clone(sounds)
}

func (s *Server) soundboardSounds(sess *session, d json.RawMessage) bool {
	var r struct {
		GuildIDs []string `json:"guild_ids"`
	}
	_ = json.Unmarshal(d, &r)
	s.mu.Lock()
	on := s.vs.sounds != nil
	var out []fluxer.SoundboardSounds
	for _, id := range r.GuildIDs {
		if _, ok := s.gs.guilds[id]; ok {
			out = append(out, fluxer.SoundboardSounds{GuildID: id, Sounds: append([]fluxer.SoundboardSound{}, s.vs.sounds[id]...)})
		}
	}
	s.mu.Unlock()
	if !on {
		return false
	}
	for _, e := range out {
		s.dispatchTo(sess, "SOUNDBOARD_SOUNDS", e)
	}
	return true
}

func (s *Server) membersChunk(r fluxer.RequestMembers) fluxer.GuildMembersChunk {
	s.mu.Lock()
	defer s.mu.Unlock()
	chunk := fluxer.GuildMembersChunk{GuildID: r.GuildID, Members: []fluxer.Member{}, ChunkCount: 1, Nonce: r.Nonce}
	for _, m := range s.gs.members[r.GuildID] {
		switch {
		case len(r.UserIDs) > 0:
			if !slices.Contains(r.UserIDs, m.User.ID) {
				continue
			}
		case r.Query != "":
			if !strings.HasPrefix(strings.ToLower(m.DisplayName()), strings.ToLower(r.Query)) {
				continue
			}
		}
		m.GuildID = ""
		chunk.Members = append(chunk.Members, m)
	}
	slices.SortFunc(chunk.Members, func(a, b fluxer.Member) int { return compareIDs(a.User.ID, b.User.ID) })
	if r.Limit > 0 && len(chunk.Members) > r.Limit {
		chunk.Members = chunk.Members[:r.Limit]
	}
	return chunk
}

func (s *Server) dispatchTo(sess *session, event string, data any) {
	raw, _ := json.Marshal(data)
	s.mu.Lock()
	sess.seq++
	f, _ := json.Marshal(map[string]any{"op": 0, "s": sess.seq, "t": event, "d": json.RawMessage(raw)})
	sess.buffer = append(sess.buffer, frame{seq: sess.seq, data: f})
	c := sess.conn
	s.mu.Unlock()
	if c != nil {
		c.write(f)
	}
}

// Commands returns the payloads of all received gateway commands with opcode op, in
// order.
func (s *Server) Commands(op int) []json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []json.RawMessage
	for _, c := range s.gw.stats.Commands {
		if c.Op == op {
			out = append(out, c.D)
		}
	}
	return out
}
