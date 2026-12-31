package voice

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/invaliduser231/fluxer-go"
)

// Errors returned by Manager and Conn.
var (
	// ErrTimeout is returned by Manager.Join and Conn.Move when no voice server grant
	// arrives within Manager.Timeout.
	ErrTimeout = errors.New("voice: no voice grant before timeout")
	// ErrClosed is returned when the connection has already been closed.
	ErrClosed = errors.New("voice: connection closed")
)

// Gateway sends voice state updates. *fluxer.Session implements it.
type Gateway interface {
	UpdateVoiceState(ctx context.Context, v fluxer.VoiceStateCommand) error
}

// Manager joins voice channels and keeps one connection per guild, or per channel
// for DM calls. It listens on a router for the voice events of the session.
type Manager struct {
	// Gateway sends the voice state commands.
	Gateway Gateway
	// Connect joins the media room of a grant. When nil, the manager uses the function Connect.
	Connect Connector
	// Timeout is how long Join and Conn.Move wait for a voice server grant. The default
	// is 10 seconds.
	Timeout time.Duration

	mu      sync.Mutex
	conns   map[string]*Conn
	pending map[string]chan result
	streams map[string]chan streamEvent
	live    map[string]*Stream
	remove  []func()
}

type result struct {
	grant *fluxer.VoiceServerUpdate
	retry time.Duration
	err   error
}

// NewManager returns a manager that sends commands through gw and registers its
// handlers on r. Close removes them again.
func NewManager(gw Gateway, r *fluxer.Router) *Manager {
	m := &Manager{
		Gateway: gw, conns: map[string]*Conn{}, pending: map[string]chan result{},
		streams: map[string]chan streamEvent{}, live: map[string]*Stream{},
	}
	m.remove = []func(){
		fluxer.On(r, m.onReady),
		fluxer.On(r, m.onServer),
		fluxer.On(r, m.onState),
		fluxer.On(r, m.onError),
		fluxer.On(r, m.onQueued),
	}
	m.remove = append(m.remove, m.streamHandlers(r)...)
	return m
}

// Close disconnects every media room and removes the router handlers. It sends no
// voice state update, so the gateway is not told to leave the channels; use
// Conn.Leave for that.
func (m *Manager) Close() {
	m.mu.Lock()
	conns := make([]*Conn, 0, len(m.conns))
	for _, c := range m.conns {
		conns = append(conns, c)
	}
	remove := m.remove
	m.remove = nil
	m.mu.Unlock()
	for _, c := range conns {
		c.disconnect()
	}
	for _, f := range remove {
		f()
	}
}

func scope(guildID, channelID string) string {
	if guildID == "" {
		return "dm:" + channelID
	}
	return guildID
}

// Conn returns the connection for a guild, or nil if there is none. DM call
// connections are not returned.
func (m *Manager) Conn(guildID string) *Conn {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.conns[guildID]
}

// Join joins a voice channel and returns once the media room is connected. An empty
// guildID joins a DM call in channelID. If a connection for the guild already
// exists, Join returns it, moving it first when channelID differs. Only one join per
// guild can run at a time. Join fails with ErrTimeout when no grant arrives within
// Timeout, and with the gateway error when the server refuses the join.
func (m *Manager) Join(ctx context.Context, guildID, channelID string, opts Options) (*Conn, error) {
	key := scope(guildID, channelID)
	m.mu.Lock()
	if c := m.conns[key]; c != nil {
		m.mu.Unlock()
		if c.ChannelID() == channelID {
			return c, nil
		}
		return c, c.Move(ctx, channelID)
	}
	m.mu.Unlock()
	c := &Conn{m: m, key: key, guildID: guildID, channelID: channelID, opts: opts, selfMute: opts.SelfMute, selfDeaf: opts.SelfDeaf}
	grant, err := m.request(ctx, c)
	if err != nil {
		return nil, err
	}
	c.connectionID = grant.ConnectionID
	if err := c.connect(ctx, grant); err != nil {
		_ = m.Gateway.UpdateVoiceState(context.WithoutCancel(ctx), fluxer.VoiceStateCommand{GuildID: guildID, ConnectionID: grant.ConnectionID})
		return nil, err
	}
	m.mu.Lock()
	m.conns[key] = c
	m.mu.Unlock()
	return c, nil
}

// request asks for a new voice connection for c and waits for its grant.
func (m *Manager) request(ctx context.Context, c *Conn) (*fluxer.VoiceServerUpdate, error) {
	m.mu.Lock()
	if _, busy := m.pending[c.key]; busy {
		m.mu.Unlock()
		return nil, errors.New("voice: a join for this guild is already running")
	}
	wait := make(chan result, 1)
	m.pending[c.key] = wait
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.pending, c.key)
		m.mu.Unlock()
	}()
	cmd := c.state()
	cmd.ConnectionID = ""
	return m.negotiate(ctx, cmd, wait)
}

// negotiate sends a join or move and waits for the grant or the refusal. A place in the queue of a
// stage sends it again.
func (m *Manager) negotiate(ctx context.Context, cmd fluxer.VoiceStateCommand, wait <-chan result) (*fluxer.VoiceServerUpdate, error) {
	timeout := cmp.Or(m.Timeout, 10*time.Second)
	for {
		if err := m.Gateway.UpdateVoiceState(ctx, cmd); err != nil {
			return nil, err
		}
		timer := time.NewTimer(timeout)
		var res result
		select {
		case res = <-wait:
			timer.Stop()
		case <-timer.C:
			return nil, ErrTimeout
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		}
		if res.retry == 0 {
			return res.grant, res.err
		}
		if err := pause(ctx, res.retry+rand.N(250*time.Millisecond)); err != nil {
			return nil, err
		}
	}
}

func pause(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// answer passes res to the join or move that is waiting under key.
func (m *Manager) answer(key string, res result) {
	m.mu.Lock()
	wait, c := m.pending[key], m.conns[key]
	m.mu.Unlock()
	if wait == nil && c != nil {
		wait = c.moving()
	}
	if wait != nil {
		offer(wait, res)
	}
}

// onReady renews the connections, because they belong to a gateway session that no longer exists.
func (m *Manager) onReady(*fluxer.Ready) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.conns {
		go c.renew()
	}
}

func (m *Manager) onServer(e *fluxer.VoiceServerUpdate) {
	key := scope(e.GuildID, e.ChannelID)
	m.mu.Lock()
	c := m.conns[key]
	m.mu.Unlock()
	if c != nil && c.ConnectionID() == e.ConnectionID {
		go c.regrant(e)
		return
	}
	if e.Token != "" || e.P2P {
		m.answer(key, result{grant: e})
	}
}

func (m *Manager) onState(e *fluxer.VoiceStateUpdate) {
	if e.ChannelID != "" {
		return
	}
	m.mu.Lock()
	var gone *Conn
	for key, c := range m.conns {
		if c.ConnectionID() == e.ConnectionID && !c.rejoining() {
			gone = c
			delete(m.conns, key)
		}
	}
	m.mu.Unlock()
	if gone != nil {
		gone.disconnect()
	}
}

func (m *Manager) onError(e *fluxer.GatewayError) {
	if !strings.HasPrefix(e.Code, "VOICE_") && !strings.HasPrefix(e.Code, "STAGE_") {
		return
	}
	m.mu.Lock()
	keys := slices.AppendSeq(slices.Collect(maps.Keys(m.pending)), maps.Keys(m.conns))
	m.mu.Unlock()
	for _, key := range keys {
		m.answer(key, result{err: e})
	}
}

func (m *Manager) onQueued(e *fluxer.VoiceJoinQueued) {
	m.answer(scope(e.GuildID, e.ChannelID), result{retry: e.RetryAfter()})
}

func (m *Manager) forget(c *Conn) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conns[c.key] == c {
		delete(m.conns, c.key)
	}
}

func (m *Manager) connector() Connector {
	if m.Connect != nil {
		return m.Connect
	}
	return Connect
}

func (m *Manager) userID(token string) string {
	if u, ok := m.Gateway.(interface{ User() fluxer.User }); ok {
		if id := u.User().ID; id != "" {
			return id
		}
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	body, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		UserID string `json:"uid"`
	}
	_ = json.Unmarshal(body, &claims)
	return claims.UserID
}

// ParseIdentity splits a LiveKit participant identity of the form
// user_<userID>_<connectionID>.
func ParseIdentity(identity string) (userID, connectionID string, ok bool) {
	rest, ok := strings.CutPrefix(identity, "user_")
	if !ok {
		return "", "", false
	}
	userID, connectionID, ok = strings.Cut(rest, "_")
	return userID, connectionID, ok && userID != "" && connectionID != ""
}
