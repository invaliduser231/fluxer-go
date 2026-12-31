package voicelab

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"
)

// fake is a voice server for tests without a real one. It checks no tokens and forwards media as it
// comes, but signalling, resumes and encryption groups work like on the real server.
type fake struct {
	t     testing.TB
	http  *httptest.Server
	media *fakeMedia

	mu       sync.Mutex
	rooms    map[string]*fakeRoom
	sessions map[string]*fakeSession
}

type fakeRoom struct {
	f        *fake
	sessions []*fakeSession
	group    *fakeGroup
}

type fakeSession struct {
	id       identity
	room     *fakeRoom
	ssrc     uint32
	layers   []map[string]any
	codecs   []fakeCodec
	codec    string
	speaking json.RawMessage
	video    json.RawMessage
	wants    map[uint32]bool
	media    *fakePeer

	ws   *websocket.Conn
	seq  int
	log  [][]byte
	live bool
}

type identity struct {
	ServerID  string           `json:"server_id"`
	ChannelID string           `json:"channel_id"`
	UserID    string           `json:"user_id"`
	SessionID string           `json:"session_id"`
	Token     string           `json:"token"`
	Streams   []map[string]any `json:"streams"`
	SeqAck    int              `json:"seq_ack"`
}

type fakeCodec struct {
	Name   string `json:"name"`
	Encode *bool  `json:"encode"`
	Decode *bool  `json:"decode"`
}

func newFake(t testing.TB) *fake {
	f := &fake{t: t, rooms: map[string]*fakeRoom{}, sessions: map[string]*fakeSession{}}
	f.media = newFakeMedia(t, f)
	f.http = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.http.Close)
	return f
}

func (f *fake) endpoint() string { return "ws" + strings.TrimPrefix(f.http.URL, "http") }

func (id identity) claims() (stage, publishes bool) {
	parts := strings.Split(id.Token, ".")
	body, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var c struct {
		Metadata string `json:"metadata"`
		Grants   struct {
			Video bool `json:"video"`
		} `json:"grants"`
	}
	_ = json.Unmarshal(body, &c)
	return strings.Contains(c.Metadata, "stage_role"), c.Grants.Video
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(1 << 20)
	ctx := context.Background()
	_ = ws.Write(ctx, websocket.MessageText, []byte(`{"op":8,"d":{"heartbeat_interval":13750,"v":9}}`))
	var s *fakeSession
	for {
		kind, data, err := ws.Read(ctx)
		if err != nil {
			f.mu.Lock()
			if s != nil && s.ws == ws {
				s.ws = nil
				if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
					s.leave()
				}
			}
			f.mu.Unlock()
			return
		}
		f.mu.Lock()
		if kind == websocket.MessageBinary {
			s.binary(data)
		} else {
			s = f.text(ws, s, data)
		}
		f.mu.Unlock()
	}
}

func (f *fake) text(ws *websocket.Conn, s *fakeSession, data []byte) *fakeSession {
	var p struct {
		Op int             `json:"op"`
		D  json.RawMessage `json:"d"`
	}
	_ = json.Unmarshal(data, &p)
	switch p.Op {
	case 0:
		return f.identify(ws, p.D)
	case 3:
		reply(ws, 6, p.D)
	case 7:
		var id identity
		_ = json.Unmarshal(p.D, &id)
		s = f.sessions[id.SessionID]
		if s == nil {
			_ = ws.Close(4006, "")
			return nil
		}
		s.ws = ws
		reply(ws, 9, nil)
		for _, b := range s.log[id.SeqAck+1:] {
			s.write(b)
		}
	default:
		s.command(p.Op, p.D)
	}
	return s
}

func reply(ws *websocket.Conn, op int, d any) {
	b, _ := json.Marshal(map[string]any{"op": op, "d": d})
	_ = ws.Write(context.Background(), websocket.MessageText, b)
}

func (f *fake) identify(ws *websocket.Conn, d json.RawMessage) *fakeSession {
	s := &fakeSession{ws: ws, ssrc: rand.Uint32()&^0xff | 1, wants: map[uint32]bool{}}
	_ = json.Unmarshal(d, &s.id)
	stage, publishes := s.id.claims()
	kind, source := "video", "camera"
	if strings.Contains(s.id.ServerID, ":") {
		kind, source = "screen", "screen"
	}
	for i, l := range s.id.Streams {
		if l["type"] == kind && publishes {
			ssrc := s.ssrc + 2 + uint32(i)*2
			s.layers = append(s.layers, map[string]any{
				"type": "video", "source": source, "rid": l["rid"], "quality": l["quality"], "active": l["active"],
				"ssrc": ssrc, "rtx_ssrc": ssrc + 1, "max_bitrate": 4_000_000, "max_framerate": 60,
			})
		}
	}
	key := s.id.ServerID + "/" + s.id.ChannelID
	s.room = f.rooms[key]
	if s.room == nil {
		s.room = &fakeRoom{f: f}
		if !stage {
			s.room.group = newFakeGroup(s.room)
		}
		f.rooms[key] = s.room
	}
	f.sessions[s.id.SessionID] = s
	token := f.media.expect(s)
	reply(ws, 2, map[string]any{
		"ssrc": s.ssrc, "ip": "127.0.0.1", "hostname": "voice.test", "port": f.media.port, "modes": []string{"aead_quic_tls13"},
		"streams": s.layers, "media_capabilities": 62, "connect_token": token,
		"quic_tls_authentication": map[string]any{"mode": "certificate_hash", "leaf_certificate_sha256s": []string{f.media.hash}},
	})
	return s
}

// send delivers a replayable event.
func (s *fakeSession) send(op int, d any) {
	b, _ := json.Marshal(map[string]any{"op": op, "d": d, "seq": s.seq})
	s.record(append([]byte{0}, b...))
}

func (s *fakeSession) sendBinary(op byte, payload ...[]byte) {
	b := binary.BigEndian.AppendUint16([]byte{1}, uint16(s.seq))
	b = append(b, op)
	for _, p := range payload {
		b = append(b, p...)
	}
	s.record(b)
}

func (s *fakeSession) record(b []byte) {
	s.seq++
	s.log = append(s.log, b)
	s.write(b)
}

// write sends a logged frame, whose first byte tells binary frames from text.
func (s *fakeSession) write(b []byte) {
	if s.ws != nil {
		_ = s.ws.Write(context.Background(), websocket.MessageType(int(b[0])+int(websocket.MessageText)), b[1:])
	}
}

func (s *fakeSession) who() map[string]any {
	return map[string]any{"user_id": s.id.UserID, "session_id": s.id.SessionID}
}

func (r *fakeRoom) others(s *fakeSession) []*fakeSession {
	var out []*fakeSession
	for _, o := range r.sessions {
		if o != s {
			out = append(out, o)
		}
	}
	return out
}

func (s *fakeSession) command(op int, d json.RawMessage) {
	switch op {
	case 1:
		var p struct {
			Codecs []fakeCodec `json:"codecs"`
		}
		_ = json.Unmarshal(d, &p)
		s.codecs = p.Codecs
		s.enter()
	case 5:
		s.speaking = d
		for _, o := range s.room.others(s) {
			o.send(5, s.merge(d))
		}
	case 12:
		s.video = d
		for _, o := range s.room.others(s) {
			o.send(12, s.merge(d))
		}
	case 14:
		var p struct {
			Codecs []fakeCodec `json:"codecs"`
		}
		_ = json.Unmarshal(d, &p)
		s.codecs = p.Codecs
		s.room.pickCodecs()
	case 15:
		s.want(d)
	case 23:
		s.room.group.ready(s)
	case 31:
		s.room.f.t.Errorf("fake voice server: %s could not apply a commit", s.id.SessionID)
	}
}

func (s *fakeSession) merge(d json.RawMessage) map[string]any {
	out := map[string]any{}
	_ = json.Unmarshal(d, &out)
	delete(out, "rtx_ssrc")
	out["user_id"], out["session_id"] = s.id.UserID, s.id.SessionID
	return out
}

func (s *fakeSession) enter() {
	version := 0
	if s.room.group != nil {
		version = 2
	}
	others := s.room.sessions
	s.room.sessions, s.live = append(s.room.sessions, s), true
	s.codec = s.pick()
	reply(s.ws, 4, map[string]any{
		"audio_codec": "opus", "video_codec": s.codec, "mode": "aead_quic_tls13", "dave_protocol_version": version,
		"media_session_id": s.id.ChannelID,
	})
	users, ids := []string{}, []string{}
	for _, o := range others {
		users, ids = append(users, o.id.UserID), append(ids, o.id.SessionID)
	}
	s.send(11, map[string]any{"user_ids": users, "session_ids": ids})
	for _, o := range others {
		if o.speaking != nil {
			s.send(5, o.merge(o.speaking))
		}
		if o.video != nil {
			s.send(12, o.merge(o.video))
		}
		o.send(11, map[string]any{"user_ids": []string{s.id.UserID}, "session_ids": []string{s.id.SessionID}})
	}
	if s.room.group != nil {
		s.sendBinary(25, s.room.group.sender())
	}
	s.room.pickCodecs()
}

func (s *fakeSession) leave() {
	if !s.live {
		return
	}
	s.live = false
	s.room.sessions = s.room.others(s)
	delete(s.room.f.sessions, s.id.SessionID)
	for _, o := range s.room.sessions {
		o.send(13, s.who())
	}
	if s.room.group != nil {
		s.room.group.left(s)
	}
}

func (s *fakeSession) pick() string {
	for _, c := range s.codecs {
		if c.Name == "opus" || c.Encode != nil && !*c.Encode {
			continue
		}
		able := true
		for _, o := range s.room.others(s) {
			able = able && (len(o.codecs) < 2 || o.decodes(c.Name))
		}
		if able {
			return c.Name
		}
	}
	return ""
}

func (s *fakeSession) decodes(name string) bool {
	for _, c := range s.codecs {
		if c.Name == name {
			return c.Decode == nil || *c.Decode
		}
	}
	return false
}

func (r *fakeRoom) pickCodecs() {
	for _, s := range r.sessions {
		if c := s.pick(); c != s.codec {
			s.codec = c
			s.send(14, map[string]any{"audio_codec": "opus", "video_codec": c})
		}
	}
}

func (s *fakeSession) want(d json.RawMessage) {
	var list map[string]any
	_ = json.Unmarshal(d, &list)
	old := s.wants
	s.wants = map[uint32]bool{}
	for _, o := range s.room.others(s) {
		demand := map[string]any{}
		for _, l := range o.layers {
			ssrc := l["ssrc"].(uint32)
			key := snowflake(uint64(ssrc))
			if q, ok := list[key]; ok {
				s.wants[ssrc], s.wants[ssrc+1], demand[key] = true, true, q
				if !old[ssrc] {
					o.media.requestKeyframe(ssrc)
				}
			}
		}
		if len(demand) > 0 {
			o.send(15, demand)
		}
	}
}

func (s *fakeSession) binary(b []byte) {
	if g := s.room.group; g != nil && len(b) > 0 {
		switch b[0] {
		case 26:
			g.keyPackage(s, b[1:])
		case 28:
			g.commit(s, b[1:])
		}
	}
}
