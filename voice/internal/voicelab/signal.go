package voicelab

import (
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"github.com/coder/websocket"
)

// Frame is one signalling frame. Binary frames have Data instead of D.
type Frame struct {
	Op   int             `json:"op"`
	D    json.RawMessage `json:"d"`
	Seq  int             `json:"seq"`
	Data []byte          `json:"-"`
}

// Ready is the part of the Ready payload the media transport needs.
type Ready struct {
	SSRC    uint32 `json:"ssrc"`
	IP      string `json:"ip"`
	Port    int    `json:"port"`
	Streams []struct {
		Type         string `json:"type"`
		Source       string `json:"source"`
		RID          string `json:"rid"`
		SSRC         uint32 `json:"ssrc"`
		RTXSSRC      uint32 `json:"rtx_ssrc"`
		Quality      int    `json:"quality"`
		Active       bool   `json:"active"`
		MaxBitrate   int    `json:"max_bitrate"`
		MaxFramerate int    `json:"max_framerate"`
	} `json:"streams"`
	ConnectToken []byte `json:"connect_token"`
	Hostname     string `json:"hostname"`
	Capabilities uint64 `json:"media_capabilities"`
	Auth         struct {
		Mode   string   `json:"mode"`
		SHA256 []string `json:"leaf_certificate_sha256s"`
	} `json:"quic_tls_authentication"`
}

// Signal is a bare signalling connection.
type Signal struct {
	Ready Ready

	ws  *websocket.Conn
	mu  sync.Mutex
	seq int
}

// Join identifies as m, offering the given stream layers, and returns after Ready. A nil streams
// offers no video. Stage members identify without end-to-end encryption.
func (l *Lab) Join(ctx context.Context, m Member, streams []map[string]any) (*Signal, error) {
	ws, _, err := websocket.Dial(ctx, strings.TrimSuffix(l.Endpoint, "/")+"/voice?v=9&encoding=json", nil)
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(5 << 20)
	s := &Signal{ws: ws, seq: -1}
	id := map[string]any{
		"server_id": m.ServerID(), "channel_id": m.ChannelID, "user_id": m.UserID, "session_id": m.ConnectionID,
		"token": cmp.Or(m.EarlyToken, l.Token(m)), "video": len(streams) > 0, "streams": streams, "max_dave_protocol_version": 2,
	}
	if m.Stage {
		id["max_dave_protocol_version"] = 0
	}
	if m.EarlyMedia != nil {
		id["early_media"] = map[string]any{"v": 1, "binding": m.EarlyMedia}
	}
	if streams == nil {
		delete(id, "streams")
	}
	if err := s.Send(ctx, 0, id); err != nil {
		return nil, err
	}
	f, err := s.Wait(ctx, 2)
	if err != nil {
		return nil, err
	}
	return s, json.Unmarshal(f.D, &s.Ready)
}

// Select sends Select Protocol with codecs and waits for Session Description. The media transport
// must have finished its setup.
func (s *Signal) Select(ctx context.Context, codecs []map[string]any) (json.RawMessage, error) {
	d := map[string]any{"protocol": "quic", "data": map[string]any{
		"address": s.Ready.IP, "port": s.Ready.Port, "mode": "aead_quic_tls13",
	}}
	if codecs != nil {
		d["codecs"] = codecs
	}
	if err := s.Send(ctx, 1, d); err != nil {
		return nil, err
	}
	f, err := s.Wait(ctx, 4)
	return f.D, err
}

// Send writes a text frame.
func (s *Signal) Send(ctx context.Context, op int, d any) error {
	data, err := json.Marshal(map[string]any{"op": op, "d": d})
	if err != nil {
		return err
	}
	return s.ws.Write(ctx, websocket.MessageText, data)
}

// SendBinary writes a binary frame.
func (s *Signal) SendBinary(ctx context.Context, op byte, payload []byte) error {
	return s.ws.Write(ctx, websocket.MessageBinary, append([]byte{op}, payload...))
}

// Read returns the next frame and answers heartbeat requests.
func (s *Signal) Read(ctx context.Context) (Frame, error) {
	kind, data, err := s.ws.Read(ctx)
	if err != nil {
		return Frame{}, err
	}
	var f Frame
	if kind == websocket.MessageBinary {
		if len(data) < 3 {
			return f, errors.New("voicelab: short binary frame")
		}
		f = Frame{Op: int(data[2]), Seq: int(binary.BigEndian.Uint16(data)), Data: data[3:]}
	} else {
		f.Seq = -1
		if err := json.Unmarshal(data, &f); err != nil {
			return f, err
		}
	}
	s.mu.Lock()
	if f.Seq >= 0 {
		s.seq = f.Seq
	}
	s.mu.Unlock()
	if f.Op == 3 || f.Op == 8 {
		return f, s.Heartbeat(ctx)
	}
	return f, nil
}

// Heartbeat sends a heartbeat that acknowledges the last frame.
func (s *Signal) Heartbeat(ctx context.Context) error {
	s.mu.Lock()
	seq := s.seq
	s.mu.Unlock()
	return s.Send(ctx, 3, map[string]any{"t": 1, "seq_ack": seq})
}

// Wait reads until a frame with op arrives and drops the frames before it.
func (s *Signal) Wait(ctx context.Context, op int) (Frame, error) {
	for {
		f, err := s.Read(ctx)
		if err != nil || f.Op == op {
			return f, err
		}
	}
}

// Close closes the connection.
func (s *Signal) Close() { _ = s.ws.Close(websocket.StatusNormalClosure, "") }
