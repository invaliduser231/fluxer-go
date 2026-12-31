package fluxervoice

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"

	"github.com/invaliduser231/fluxer-go/voice/dave"
	"github.com/invaliduser231/fluxer-go/voice/internal/media"
)

// ErrNoVideo is returned when the voice server assigned no video layers to this connection, because
// none were offered or the bot may not send video.
var ErrNoVideo = errors.New("voice: no video layers assigned")

type sending struct {
	speaking int
	video    bool
	codec    media.Codec
	limits   map[uint32]bool
}

func (c *Conn) media() *media.Plane {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.plane
}

// SSRC returns the audio stream of this connection.
func (c *Conn) SSRC() uint32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ready.SSRC
}

// Layers returns the video layers the voice server assigned.
func (c *Conn) Layers() []Layer {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.ready.Streams)
}

// Paused reports whether the current limits stop a layer.
func (c *Conn) Paused(ssrc uint32) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sending.limits[ssrc]
}

// Members returns the other connections in the room.
func (c *Conn) Members() []Member { return c.roster.list() }

// Encrypted reports whether media is end-to-end encrypted, which it is outside of stages.
func (c *Conn) Encrypted() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.encrypted
}

// Keyed reports whether frames can be sent. An encrypted room has no keys while the bot is alone.
func (c *Conn) Keyed() bool { return !c.Encrypted() || c.group.keyed.Load() }

// WaitKeyed waits for the first key of an encrypted room with other members in it.
func (c *Conn) WaitKeyed(ctx context.Context) error {
	if c.Keyed() || len(c.Members()) == 0 {
		return nil
	}
	select {
	case <-c.group.first:
		return nil
	case <-c.done:
		return ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

// PrivacyCode returns the code all members of the encrypted room share in this epoch.
func (c *Conn) PrivacyCode() (string, error) {
	if c.group.sess == nil {
		return "", ErrClosed
	}
	return c.group.sess.PrivacyCode()
}

// VerificationCode returns the code this connection shares with one member.
func (c *Conn) VerificationCode(m Member) (string, error) {
	if c.group.sess == nil {
		return "", ErrClosed
	}
	id, err := dave.Identity(m.UserID, m.ConnectionID)
	if err != nil {
		return "", err
	}
	return c.group.sess.VerificationCode(id)
}

// Speak announces the speaking flags of the audio stream when they change.
func (c *Conn) Speak(flags int) {
	c.mu.Lock()
	changed := c.sending.speaking != flags
	c.sending.speaking = flags
	ssrc := c.ready.SSRC
	c.mu.Unlock()
	if changed {
		c.send(outgoing{op: opSpeaking, d: map[string]any{"speaking": flags, "ssrc": ssrc}}, false)
	}
}

// SendAudio sends one Opus frame of 20 ms.
func (c *Conn) SendAudio(opus []byte, level uint8) error {
	p := c.media()
	if p == nil {
		return ErrClosed
	}
	return p.SendAudio(c.SSRC(), opus, media.AudioMeta{Level: level})
}

// EndAudio marks the end of a stretch of speech.
func (c *Conn) EndAudio() error {
	p := c.media()
	if p == nil {
		return ErrClosed
	}
	err := p.EndAudio(c.SSRC())
	c.Speak(0)
	return err
}

// StartVideo announces every assigned layer.
func (c *Conn) StartVideo() error {
	c.mu.Lock()
	if len(c.ready.Streams) == 0 || c.plane == nil {
		defer c.mu.Unlock()
		if c.plane == nil {
			return ErrClosed
		}
		return ErrNoVideo
	}
	c.sending.video = true
	err := c.applyLayers()
	d := c.videoState()
	c.mu.Unlock()
	c.send(outgoing{op: opVideo, d: d}, false)
	return err
}

// StopVideo announces that the layers have ended.
func (c *Conn) StopVideo() {
	c.mu.Lock()
	c.sending.video = false
	d := c.videoState()
	c.mu.Unlock()
	c.send(outgoing{op: opVideo, d: d}, false)
}

// SendVideo sends one access unit on a layer.
func (c *Conn) SendVideo(ssrc uint32, unit []byte, meta media.VideoMeta) error {
	c.mu.Lock()
	p, off := c.plane, c.sending.limits[ssrc] || !c.sending.video || !c.sending.codec.Video()
	c.mu.Unlock()
	if p == nil {
		return ErrClosed
	}
	if off {
		return nil
	}
	return p.SendVideo(ssrc, unit, meta)
}

func (c *Conn) applyLayers() error {
	if c.plane == nil || !c.sending.video || !c.sending.codec.Video() {
		return nil
	}
	for _, l := range c.ready.Streams {
		err := c.plane.AddSource(media.Source{
			SSRC: l.SSRC, RTXSSRC: l.RTXSSRC, RID: l.RID, Codec: c.sending.codec,
			MaxBitrate: l.MaxBitrate,
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (c *Conn) videoState() map[string]any {
	d := map[string]any{"audio_ssrc": c.ready.SSRC, "video_ssrc": 0, "rtx_ssrc": 0, "streams": []any{}}
	if !c.sending.video {
		return d
	}
	layers := slices.Clone(c.ready.Streams)
	slices.SortStableFunc(layers, func(a, b Layer) int { return b.Quality - a.Quality })
	streams := make([]map[string]any, len(layers))
	for i, l := range layers {
		streams[i] = map[string]any{
			"type": "video", "rid": l.RID, "ssrc": l.SSRC, "rtx_ssrc": l.RTXSSRC,
			"quality": l.Quality, "active": !c.sending.limits[l.SSRC],
		}
	}
	d["video_ssrc"], d["rtx_ssrc"], d["streams"] = layers[0].SSRC, layers[0].RTXSSRC, streams
	return d
}

func (c *Conn) setCodec(name string) {
	codec, _ := media.ParseCodec(name)
	c.mu.Lock()
	changed := c.sending.codec != codec
	c.sending.codec = codec
	err := c.applyLayers()
	c.mu.Unlock()
	if err != nil {
		c.log.Warn("voice video codec not applied", "codec", name, "err", err)
	}
	if changed {
		c.events.SendCodec(codec)
	}
}

// SetCodecs replaces the video codecs this side can send and receive.
func (c *Conn) SetCodecs(codecs []VideoCodec) {
	list, params := offers(codecs)
	c.mu.Lock()
	c.codecs, c.params = list, params
	if c.plane != nil {
		c.plane.SetCodecs(params)
	}
	c.mu.Unlock()
	c.send(outgoing{op: opSessionUpdate, d: map[string]any{"codecs": list}}, true)
}

func (c *Conn) onSessionUpdate(d json.RawMessage) error {
	var p descriptionPayload
	if err := json.Unmarshal(d, &p); err != nil {
		return err
	}
	c.setCodec(p.VideoCodec)
	return nil
}

func (c *Conn) onDemand(d json.RawMessage) error {
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal(d, &raw); err != nil {
		return err
	}
	out := map[uint32]int{}
	for key, v := range raw {
		ssrc, err := strconv.ParseUint(key, 10, 32)
		if err != nil {
			continue
		}
		var q int
		if json.Unmarshal(v, &q) == nil {
			out[uint32(ssrc)] = q
		}
	}
	c.events.Demand(out)
	return nil
}

// Want asks for a remote video stream at a quality from 0 to 100, where 0 stops it.
func (c *Conn) Want(ssrc uint32, quality int) {
	c.mu.Lock()
	if quality <= 0 {
		delete(c.wants, ssrc)
	} else {
		c.wants[ssrc] = min(quality, 100)
	}
	d := c.sinkWants()
	c.mu.Unlock()
	c.send(outgoing{op: opSinkWants, d: d}, false)
}

func (c *Conn) sinkWants() map[string]int {
	d := map[string]int{}
	for _, ssrc := range slices.Sorted(maps.Keys(c.wants)) {
		d[strconv.FormatUint(uint64(ssrc), 10)] = c.wants[ssrc]
	}
	return d
}

// RequestKeyframe asks the sender of a remote video stream for a keyframe.
func (c *Conn) RequestKeyframe(ssrc uint32) {
	if p := c.media(); p != nil {
		p.RequestKeyframe(ssrc)
	}
}

// refreshVideo asks for keyframes after a key change, because pictures sent before it may not have
// been readable.
func (c *Conn) refreshVideo() {
	c.mu.Lock()
	p, wanted := c.plane, slices.Collect(maps.Keys(c.wants))
	c.mu.Unlock()
	if p == nil {
		return
	}
	for _, ssrc := range wanted {
		p.RequestKeyframe(ssrc)
	}
}

// restate repeats the state a dropped socket may have lost.
func (c *Conn) restate(s *socket) error {
	c.mu.Lock()
	speaking := map[string]any{"speaking": c.sending.speaking, "ssrc": c.ready.SSRC}
	video, hasVideo := c.videoState(), len(c.ready.Streams) > 0
	wants := c.sinkWants()
	c.mu.Unlock()
	if err := s.send(opSpeaking, speaking); err != nil {
		return err
	}
	if hasVideo {
		if err := s.send(opVideo, video); err != nil {
			return err
		}
	}
	if len(wants) == 0 {
		return nil
	}
	return s.send(opSinkWants, wants)
}
