package voice

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/invaliduser231/fluxer-go"
)

const (
	rejoinAttempts = 6
	rejoinWaitMax  = 30 * time.Second
)

var grantGrace = 2 * time.Second

// Conn is a voice connection created by Manager.Join.
type Conn struct {
	m       *Manager
	key     string
	guildID string
	opts    Options

	playing sync.Mutex

	mu           sync.Mutex
	channelID    string
	connectionID string
	room         Room
	fluxerVoice  bool
	audio        *AudioTrack
	video        *VideoTrack
	selfMute     bool
	selfDeaf     bool
	selfVideo    bool
	selfStream   bool
	closed       bool
	rejoin       bool
	gen          int
	moved        chan result
}

// GuildID returns the guild of the connection, or an empty string for a DM call.
func (c *Conn) GuildID() string { return c.guildID }

// ChannelID returns the current voice channel, which changes after Move.
func (c *Conn) ChannelID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.channelID
}

// ConnectionID returns the connection ID assigned by the gateway. It changes when the connection
// had to rejoin.
func (c *Conn) ConnectionID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connectionID
}

// Room returns the current media room, or nil while there is none. It is a *LiveKitRoom for calls
// on LiveKit.
func (c *Conn) Room() Room {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.room
}

func (c *Conn) onFluxerVoice() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fluxerVoice
}

func (c *Conn) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

func (c *Conn) log() *slog.Logger {
	if c.opts.Logger != nil {
		return c.opts.Logger
	}
	return slog.Default()
}

func (c *Conn) rejoining() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rejoin
}

func (c *Conn) connect(ctx context.Context, e *fluxer.VoiceServerUpdate) error {
	c.mu.Lock()
	c.gen++
	gen := c.gen
	c.mu.Unlock()
	g := Grant{VoiceServerUpdate: *e, UserID: c.m.userID(e.Token)}
	room, err := c.m.connector()(ctx, g, c.opts, func(err error, retry bool) { go c.dropped(gen, err, retry) })
	if err != nil {
		return err
	}
	c.mu.Lock()
	if c.closed || c.gen != gen {
		c.mu.Unlock()
		room.Close()
		return ErrClosed
	}
	old := c.room
	c.room = room
	c.channelID, c.connectionID, c.fluxerVoice = e.ChannelID, e.ConnectionID, e.FluxerVoice
	audio, video := c.audio, c.video
	c.mu.Unlock()
	if old != nil {
		old.Close()
	}
	if audio != nil {
		audio.attach(room)
	}
	if video != nil {
		video.attach(room)
	}
	return nil
}

func (c *Conn) dropped(gen int, err error, retry bool) {
	c.mu.Lock()
	if c.closed || c.gen != gen || c.rejoin {
		c.mu.Unlock()
		return
	}
	c.rejoin = retry
	c.mu.Unlock()
	if retry && c.recover(gen, grantGrace) {
		return
	}
	c.disconnect()
	if c.opts.OnDisconnect != nil {
		c.opts.OnDisconnect(err)
	}
}

// renew replaces a connection of an earlier gateway session. The media keeps running meanwhile.
func (c *Conn) renew() {
	c.mu.Lock()
	if c.closed || c.rejoin {
		c.mu.Unlock()
		return
	}
	c.rejoin, c.connectionID = true, ""
	gen := c.gen
	c.mu.Unlock()
	if c.recover(gen, 0) {
		return
	}
	c.disconnect()
	if c.opts.OnDisconnect != nil {
		c.opts.OnDisconnect(errors.New("voice: could not rejoin with the new gateway session"))
	}
}

// recover asks for a new grant after giving Fluxer the time to send one by itself.
func (c *Conn) recover(gen int, wait time.Duration) bool {
	defer func() {
		c.mu.Lock()
		c.rejoin = false
		c.mu.Unlock()
	}()
	ctx := context.Background()
	for range rejoinAttempts {
		_ = pause(ctx, wait)
		c.mu.Lock()
		done, current := c.closed, c.gen == gen
		c.mu.Unlock()
		if done || !current {
			return true
		}
		if c.reenter(ctx) == nil {
			return true
		}
		c.mu.Lock()
		gen = c.gen
		c.mu.Unlock()
		wait = min(max(wait*2, grantGrace), rejoinWaitMax)
	}
	return false
}

func (c *Conn) reenter(ctx context.Context) error {
	old := c.state()
	if old.ConnectionID != "" {
		leave := fluxer.VoiceStateCommand{GuildID: old.GuildID, ConnectionID: old.ConnectionID}
		if err := c.m.Gateway.UpdateVoiceState(ctx, leave); err != nil {
			return err
		}
		c.mu.Lock()
		c.connectionID = ""
		c.mu.Unlock()
	}
	grant, err := c.m.request(ctx, c)
	if err != nil {
		return err
	}
	dial, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	return c.connect(dial, grant)
}

func (c *Conn) regrant(e *fluxer.VoiceServerUpdate) {
	c.mu.Lock()
	moved := c.moved
	c.mu.Unlock()
	if moved != nil && e.Endpoint != "" {
		select {
		case moved <- result{grant: e}:
			return
		default:
		}
	}
	if e.FluxerVoice && e.Endpoint == "" {
		c.detach()
		return
	}
	ctx, stop := context.WithTimeout(context.Background(), 30*time.Second)
	defer stop()
	if err := c.connect(ctx, e); err != nil && !errors.Is(err, ErrClosed) {
		c.mu.Lock()
		gen := c.gen
		c.mu.Unlock()
		c.dropped(gen, err, true)
	}
}

// detach closes the room of a voice server that is gone while the next grant is on its way.
func (c *Conn) detach() {
	c.mu.Lock()
	room := c.room
	c.room = nil
	c.gen++
	gen := c.gen
	c.mu.Unlock()
	if room != nil {
		room.Close()
	}
	time.AfterFunc(10*time.Second, func() { c.dropped(gen, errors.New("voice: voice server is gone"), true) })
}

func (c *Conn) state() fluxer.VoiceStateCommand {
	c.mu.Lock()
	defer c.mu.Unlock()
	return fluxer.VoiceStateCommand{
		GuildID: c.guildID, ChannelID: c.channelID, ConnectionID: c.connectionID,
		SelfMute: c.selfMute, SelfDeaf: c.selfDeaf, SelfVideo: c.selfVideo, SelfStream: c.selfStream,
		FluxerVoice: !c.opts.LiveKitOnly,
	}
}

func (c *Conn) update(ctx context.Context, change func()) error {
	c.mu.Lock()
	change()
	c.mu.Unlock()
	return c.m.Gateway.UpdateVoiceState(ctx, c.state())
}

// SetMute changes the bot's self mute state on the gateway.
func (c *Conn) SetMute(ctx context.Context, mute bool) error {
	return c.update(ctx, func() { c.selfMute = mute })
}

// SetDeaf changes the bot's self deaf state on the gateway.
func (c *Conn) SetDeaf(ctx context.Context, deaf bool) error {
	return c.update(ctx, func() { c.selfDeaf = deaf })
}

// Move switches the connection to another channel and reconnects the media room
// once the new grant arrives. It fails with the gateway error when the server refuses
// the move and with ErrTimeout when no grant arrives within Manager.Timeout. The
// connection then stays where it is, unless the grant arrives later. Only one move can
// run at a time.
func (c *Conn) Move(ctx context.Context, channelID string) error {
	moved := make(chan result, 1)
	c.mu.Lock()
	switch {
	case c.closed:
		c.mu.Unlock()
		return ErrClosed
	case c.moved != nil:
		c.mu.Unlock()
		return errors.New("voice: a move of this connection is already running")
	}
	c.moved = moved
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.moved = nil
		c.mu.Unlock()
	}()
	cmd := c.state()
	cmd.ChannelID = channelID
	grant, err := c.m.negotiate(ctx, cmd, moved)
	if err != nil {
		return err
	}
	return c.connect(ctx, grant)
}

func (c *Conn) moving() chan result {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.moved
}

// Leave closes the media room and tells the gateway to leave the channel. The Conn
// cannot be used afterwards.
func (c *Conn) Leave(ctx context.Context) error {
	cmd := c.state()
	cmd.ChannelID = ""
	c.disconnect()
	return c.m.Gateway.UpdateVoiceState(ctx, cmd)
}

func (c *Conn) disconnect() {
	c.mu.Lock()
	room := c.room
	c.room, c.closed = nil, true
	c.mu.Unlock()
	c.m.forget(c)
	c.m.endStreams(c)
	if room != nil {
		room.Close()
	}
}

type encryptedRoom interface {
	privacyCode() (string, error)
	verificationCode(userID, connectionID string) (string, error)
}

// PrivacyCode returns the code every member of an end-to-end encrypted call sees. It changes with
// the members. Only calls on the Fluxer voice server have one.
func (c *Conn) PrivacyCode() (string, error) {
	if r, ok := c.Room().(encryptedRoom); ok {
		return r.privacyCode()
	}
	return "", ErrUnsupported
}

// VerificationCode returns the code the bot shares with one other connection of an end-to-end
// encrypted call.
func (c *Conn) VerificationCode(userID, connectionID string) (string, error) {
	if r, ok := c.Room().(encryptedRoom); ok {
		return r.verificationCode(userID, connectionID)
	}
	return "", ErrUnsupported
}
