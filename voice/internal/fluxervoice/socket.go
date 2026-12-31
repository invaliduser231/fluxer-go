package fluxervoice

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const writeTimeout = 10 * time.Second

var errHeartbeat = errors.New("voice: voice server stopped answering heartbeats")

type frame struct {
	op     int
	seq    int
	d      json.RawMessage
	binary []byte
}

// socket is one signalling WebSocket. A connection uses several over its life when it resumes.
type socket struct {
	ws     *websocket.Conn
	ctx    context.Context
	cancel context.CancelCauseFunc

	beating sync.Once
	missed  atomic.Int32
	nonce   atomic.Int64
}

func socketURL(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	if u.Scheme != "ws" && u.Scheme != "wss" || u.Host == "" {
		return "", fmt.Errorf("voice: endpoint %q is not a WebSocket URL", endpoint)
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + "/voice"
	u.RawPath, u.Fragment = "", ""
	u.RawQuery = "v=9&encoding=json"
	return u.String(), nil
}

func openSocket(ctx context.Context, endpoint string, client *http.Client) (*socket, error) {
	u, err := socketURL(endpoint)
	if err != nil {
		return nil, err
	}
	dctx, stop := context.WithTimeout(ctx, writeTimeout)
	defer stop()
	ws, resp, err := websocket.Dial(dctx, u, &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		if resp != nil && resp.StatusCode >= 400 {
			return nil, fmt.Errorf("voice: voice server refused the connection with %s: %w", resp.Status, err)
		}
		return nil, err
	}
	ws.SetReadLimit(serverFrameMax + 16)
	s := &socket{ws: ws}
	s.ctx, s.cancel = context.WithCancelCause(context.WithoutCancel(ctx))
	return s, nil
}

func (s *socket) read() (frame, error) {
	kind, data, err := s.ws.Read(s.ctx)
	if err != nil {
		return frame{}, s.reason(err)
	}
	if kind == websocket.MessageBinary {
		if len(data) < 3 {
			return frame{}, errors.New("voice: short binary frame")
		}
		return frame{op: int(data[2]), seq: int(binary.BigEndian.Uint16(data)), binary: data[3:]}, nil
	}
	var p struct {
		Op  int             `json:"op"`
		D   json.RawMessage `json:"d"`
		Seq *int            `json:"seq"`
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return frame{}, err
	}
	f := frame{op: p.Op, d: p.D, seq: -1}
	if p.Seq != nil {
		f.seq = *p.Seq
	}
	return f, nil
}

func (s *socket) reason(err error) error {
	var ce websocket.CloseError
	if errors.As(err, &ce) {
		return &CloseError{Code: int(ce.Code), Reason: ce.Reason}
	}
	if cause := context.Cause(s.ctx); cause != nil && !errors.Is(cause, context.Canceled) {
		return cause
	}
	return err
}

func (s *socket) send(op int, d any) error {
	data, err := json.Marshal(struct {
		Op int `json:"op"`
		D  any `json:"d"`
	}{op, d})
	if err != nil {
		return err
	}
	return s.write(websocket.MessageText, data)
}

func (s *socket) sendBinary(op byte, payload []byte) error {
	if op == opCommitWelcome && len(payload) >= clientFrameMax {
		return s.sendChunks(payload)
	}
	return s.write(websocket.MessageBinary, append([]byte{op}, payload...))
}

func (s *socket) sendChunks(payload []byte) error {
	size := uint32(len(payload))
	for i := byte(0); len(payload) > 0; i++ {
		n := min(len(payload), commitChunkMax)
		buf := binary.BigEndian.AppendUint32([]byte{opCommitChunk, i}, size)
		if err := s.write(websocket.MessageBinary, append(buf, payload[:n]...)); err != nil {
			return err
		}
		payload = payload[n:]
	}
	return nil
}

func (s *socket) write(kind websocket.MessageType, data []byte) error {
	ctx, stop := context.WithTimeout(s.ctx, writeTimeout)
	defer stop()
	return s.ws.Write(ctx, kind, data)
}

func (s *socket) heartbeat(seq int) error {
	return s.send(opHeartbeat, map[string]any{"t": s.nonce.Add(1), "seq_ack": seq})
}

// beat sends heartbeats until the socket ends. Two unanswered ones end it.
func (s *socket) beat(interval time.Duration, seq func() int) {
	s.beating.Do(func() {
		go func() {
			t := time.NewTicker(interval)
			defer t.Stop()
			for {
				if s.missed.Add(1) > 2 {
					s.cancel(errHeartbeat)
					return
				}
				if err := s.heartbeat(seq()); err != nil {
					s.cancel(err)
					return
				}
				select {
				case <-s.ctx.Done():
					return
				case <-t.C:
				}
			}
		}()
	})
}

func (s *socket) close(code int, reason string) {
	_ = s.ws.Close(websocket.StatusCode(code), reason)
	s.cancel(context.Canceled)
}

func (s *socket) drop() {
	_ = s.ws.CloseNow()
	s.cancel(context.Canceled)
}
