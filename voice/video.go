package voice

import (
	"context"
	"errors"
	"sync"
	"time"
)

// VideoTrack is the camera of a connection. Like an AudioTrack it survives moves and rejoins, after
// which OnKeyframeRequest is called.
type VideoTrack struct {
	c    *Conn
	opts VideoOptions

	mu     sync.Mutex
	w      VideoWriter
	closed bool
}

func (t *VideoTrack) attach(r Room) {
	w, err := r.Video(Camera, t.opts)
	if err != nil {
		t.c.log().Warn("voice video stream not started", "err", err)
		return
	}
	t.mu.Lock()
	closed := t.closed
	if !closed {
		t.w = w
	}
	t.mu.Unlock()
	if closed {
		_ = w.Close()
		return
	}
	if t.opts.OnKeyframeRequest != nil {
		t.opts.OnKeyframeRequest()
	}
}

// StartVideo turns the bot's camera on. It needs the permission to stream video in the channel.
func (c *Conn) StartVideo(ctx context.Context, opts VideoOptions) (*VideoTrack, error) {
	c.mu.Lock()
	room := c.room
	switch {
	case c.closed || room == nil:
		c.mu.Unlock()
		return nil, ErrClosed
	case c.video != nil:
		c.mu.Unlock()
		return nil, ErrBusy
	}
	t := &VideoTrack{c: c, opts: opts}
	c.video = t
	c.mu.Unlock()
	w, err := room.Video(Camera, opts)
	if err == nil {
		t.mu.Lock()
		t.w = w
		t.mu.Unlock()
		err = c.update(ctx, func() { c.selfVideo = true })
	}
	if err != nil {
		_ = t.Close()
		return nil, err
	}
	return t, nil
}

// WriteFrame sends one encoded picture.
func (t *VideoTrack) WriteFrame(data []byte) error {
	t.mu.Lock()
	w, closed := t.w, t.closed
	t.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if w == nil {
		return nil
	}
	err := w.WriteFrame(data)
	if errors.Is(err, ErrClosed) && !t.c.isClosed() {
		return nil
	}
	return err
}

// Close turns the camera off.
func (t *VideoTrack) Close() error {
	t.mu.Lock()
	w, done := t.w, t.closed
	t.w, t.closed = nil, true
	t.mu.Unlock()
	if done {
		return nil
	}
	c := t.c
	c.mu.Lock()
	on := c.selfVideo && !c.closed
	c.selfVideo = false
	if c.video == t {
		c.video = nil
	}
	c.mu.Unlock()
	var err error
	if w != nil {
		err = w.Close()
	}
	if on {
		ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		err = errors.Join(err, c.m.Gateway.UpdateVoiceState(ctx, c.state()))
	}
	return err
}
