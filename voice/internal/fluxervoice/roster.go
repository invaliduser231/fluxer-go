package fluxervoice

import (
	"encoding/json"
	"slices"
	"sync"

	"github.com/invaliduser231/fluxer-go/voice/internal/media"
)

type participant struct {
	Member
	id      uint64
	flags   map[uint32]int
	streams map[Kind]Stream
}

// roster tracks the other connections in the room and which stream belongs to whom.
type roster struct {
	c *Conn

	mu      sync.RWMutex
	members map[string]*participant
	ids     map[uint64]bool
	owners  map[uint32]uint64
}

func newRoster(c *Conn) *roster {
	return &roster{c: c, members: map[string]*participant{}, ids: map[uint64]bool{}, owners: map[uint32]uint64{}}
}

func (r *roster) knows(id uint64) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.ids[id]
}

func (r *roster) owner(ssrc uint32) uint64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.owners[ssrc]
}

func (r *roster) list() []Member {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Member, 0, len(r.members))
	for _, p := range r.members {
		out = append(out, p.Member)
	}
	return out
}

func (r *roster) handle(f frame) error {
	switch f.op {
	case opClientsConnect:
		return r.onConnect(f.d)
	case opClientDisconnect:
		return r.onDisconnect(f.d)
	case opSpeaking:
		return r.onSpeaking(f.d)
	case opVideo:
		return r.onVideo(f.d)
	case opClientPlatform:
		return r.onPlatform(f.d)
	}
	return nil
}

func (r *roster) onConnect(d json.RawMessage) error {
	var p struct {
		UserIDs    []string `json:"user_ids"`
		SessionIDs []string `json:"session_ids"`
	}
	if err := json.Unmarshal(d, &p); err != nil {
		return err
	}
	for i, user := range p.UserIDs {
		if i < len(p.SessionIDs) {
			r.join(user, p.SessionIDs[i])
		}
	}
	return nil
}

func (r *roster) join(userID, sessionID string) *participant {
	r.mu.Lock()
	p := r.members[sessionID]
	if p != nil && p.UserID == userID {
		r.mu.Unlock()
		return p
	}
	p = &participant{
		Member: Member{UserID: userID, ConnectionID: sessionID}, id: daveID(userID, sessionID),
		flags: map[uint32]int{}, streams: map[Kind]Stream{},
	}
	r.members[sessionID] = p
	r.ids[p.id] = true
	r.mu.Unlock()
	r.c.events.Joined(p.Member)
	return p
}

func (r *roster) onDisconnect(d json.RawMessage) error {
	var p struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(d, &p); err != nil {
		return err
	}
	r.mu.RLock()
	m := r.members[p.SessionID]
	r.mu.RUnlock()
	if m == nil {
		return nil
	}
	for kind := range m.streams {
		r.end(m, kind)
	}
	r.mu.Lock()
	delete(r.members, p.SessionID)
	delete(r.ids, m.id)
	r.mu.Unlock()
	r.c.events.Left(m.Member)
	return nil
}

func (r *roster) onPlatform(d json.RawMessage) error {
	var p struct {
		SessionID string `json:"session_id"`
		Platform  int    `json:"platform"`
	}
	if err := json.Unmarshal(d, &p); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if m := r.members[p.SessionID]; m != nil {
		m.Mobile = p.Platform == 1
	}
	return nil
}

func (r *roster) onSpeaking(d json.RawMessage) error {
	var p struct {
		UserID    string `json:"user_id"`
		SessionID string `json:"session_id"`
		Speaking  int    `json:"speaking"`
		SSRC      uint32 `json:"ssrc"`
	}
	if err := json.Unmarshal(d, &p); err != nil {
		return err
	}
	if p.SessionID == r.c.cfg.ConnectionID || p.SSRC == 0 {
		return nil
	}
	m := r.join(p.UserID, p.SessionID)
	r.audio(m, p.SSRC, p.Speaking&SpeakingSoundshare != 0)
	if m.flags[p.SSRC] != p.Speaking {
		m.flags[p.SSRC] = p.Speaking
		r.c.events.Speaking(m.Member, p.Speaking)
	}
	return nil
}

func (r *roster) audio(m *participant, ssrc uint32, screen bool) {
	if known, ok := m.streams[ScreenAudio]; ok && known.SSRC == ssrc {
		return
	}
	kind := Microphone
	if screen || r.c.cfg.streaming() {
		kind = ScreenAudio
	}
	r.set(m, Stream{Member: m.Member, Kind: kind, SSRC: ssrc})
}

func (r *roster) onVideo(d json.RawMessage) error {
	var p struct {
		UserID    string  `json:"user_id"`
		SessionID string  `json:"session_id"`
		Source    string  `json:"source"`
		AudioSSRC uint32  `json:"audio_ssrc"`
		VideoSSRC uint32  `json:"video_ssrc"`
		Streams   []Layer `json:"streams"`
	}
	if err := json.Unmarshal(d, &p); err != nil {
		return err
	}
	if p.SessionID == r.c.cfg.ConnectionID {
		return nil
	}
	m := r.join(p.UserID, p.SessionID)
	screen := p.Source == sourceScreen || r.c.cfg.streaming()
	if p.AudioSSRC != 0 {
		r.audio(m, p.AudioSSRC, screen)
	}
	kind := Camera
	if screen {
		kind = Screen
	}
	layers := slices.DeleteFunc(p.Streams, func(l Layer) bool { return l.SSRC == 0 || !l.Active })
	if p.VideoSSRC == 0 || len(layers) == 0 {
		r.end(m, kind)
		return nil
	}
	slices.SortStableFunc(layers, func(a, b Layer) int { return b.Quality - a.Quality })
	r.set(m, Stream{Member: m.Member, Kind: kind, SSRC: layers[0].SSRC, Layers: layers})
	return nil
}

func (s Stream) ssrcs() []media.Remote {
	if len(s.Layers) == 0 {
		return []media.Remote{{SSRC: s.SSRC}}
	}
	out := make([]media.Remote, len(s.Layers))
	for i, l := range s.Layers {
		out[i] = media.Remote{SSRC: l.SSRC, RTXSSRC: l.RTXSSRC, Video: true}
	}
	return out
}

func (r *roster) set(m *participant, s Stream) {
	old, had := m.streams[s.Kind]
	next := s.ssrcs()
	if had && slices.Equal(old.ssrcs(), next) {
		return
	}
	plane := r.c.media()
	r.mu.Lock()
	for _, o := range old.ssrcs() {
		if had && !slices.ContainsFunc(next, func(n media.Remote) bool { return n.SSRC == o.SSRC }) {
			delete(r.owners, o.SSRC)
			if plane != nil {
				plane.RemoveRemote(o.SSRC)
			}
		}
	}
	for _, n := range next {
		r.owners[n.SSRC] = m.id
	}
	m.streams[s.Kind] = s
	r.mu.Unlock()
	if plane != nil {
		for _, n := range next {
			if err := plane.AddRemote(n); err != nil {
				r.c.log.Warn("voice stream not added", "ssrc", n.SSRC, "err", err)
			}
		}
	}
	if had && old.SSRC != s.SSRC {
		r.c.events.StreamEnded(old.SSRC)
	}
	r.c.events.Stream(s)
}

func (r *roster) end(m *participant, kind Kind) {
	s, ok := m.streams[kind]
	if !ok {
		return
	}
	plane := r.c.media()
	r.mu.Lock()
	delete(m.streams, kind)
	for _, o := range s.ssrcs() {
		delete(r.owners, o.SSRC)
	}
	r.mu.Unlock()
	if plane != nil {
		for _, o := range s.ssrcs() {
			plane.RemoveRemote(o.SSRC)
		}
	}
	r.c.events.StreamEnded(s.SSRC)
}
