package voice

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"time"
)

// ErrBusy is returned when the connection already sends a stream of that kind.
var ErrBusy = errors.New("voice: already sending")

const (
	playAhead = 50
	playLate  = 200 * time.Millisecond
	readyWait = 5 * time.Second
)

// AudioTrack is the microphone stream of a connection. It continues in the new room when the
// connection moves or rejoins. Packets written while there is no room are dropped.
type AudioTrack struct {
	c    *Conn
	name string

	mu     sync.Mutex
	w      AudioWriter
	closed bool
}

func (t *AudioTrack) attach(r Room) {
	w, err := r.Audio(Microphone, t.name)
	if err != nil {
		t.c.log().Warn("voice audio stream not started", "err", err)
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		_ = w.Close()
		return
	}
	t.w = w
}

// WriteOpus sends one 48 kHz Opus packet. The caller keeps the pace, one packet per its duration.
func (t *AudioTrack) WriteOpus(packet []byte) error {
	t.mu.Lock()
	w, closed := t.w, t.closed
	t.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if w == nil {
		return nil
	}
	return t.tolerate(w.WriteOpus(packet))
}

// Pause marks a stretch without audio, so that others stop seeing the bot as speaking. The next
// packet ends it.
func (t *AudioTrack) Pause() error {
	t.mu.Lock()
	w := t.w
	t.mu.Unlock()
	if w == nil {
		return nil
	}
	return t.tolerate(w.Pause())
}

func (t *AudioTrack) tolerate(err error) error {
	if errors.Is(err, ErrClosed) && !t.c.isClosed() {
		return nil
	}
	return err
}

// Close ends the stream.
func (t *AudioTrack) Close() error {
	t.mu.Lock()
	w := t.w
	t.w, t.closed = nil, true
	t.mu.Unlock()
	t.c.mu.Lock()
	if t.c.audio == t {
		t.c.audio = nil
	}
	t.c.mu.Unlock()
	if w == nil {
		return nil
	}
	return w.Close()
}

// OpusTrack starts the microphone stream for callers that produce Opus packets themselves. A
// connection has one at a time; Play uses it too.
func (c *Conn) OpusTrack(name string) (*AudioTrack, error) {
	c.mu.Lock()
	if c.closed || c.audio != nil {
		defer c.mu.Unlock()
		if c.closed {
			return nil, ErrClosed
		}
		return nil, ErrBusy
	}
	t := &AudioTrack{c: c, name: name}
	c.audio = t
	room := c.room
	c.mu.Unlock()
	if room != nil {
		t.attach(room)
	}
	return t, nil
}

// Play sends an Ogg Opus stream and blocks until it has been sent or ctx is done. It closes ogg.
// Calls on the same Conn run one after another.
func (c *Conn) Play(ctx context.Context, ogg io.ReadCloser) error {
	defer ogg.Close()
	c.playing.Lock()
	defer c.playing.Unlock()
	t, err := c.OpusTrack("audio")
	if err != nil {
		return err
	}
	defer t.Close()
	c.waitReady(ctx)
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	packets, failed := prefetch(ctx, ogg)
	timer := time.NewTimer(0)
	defer timer.Stop()
	due := time.Now()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case p, ok := <-packets:
			if !ok {
				return <-failed
			}
			if late := time.Since(due); late > playLate {
				due = time.Now()
			}
			timer.Reset(time.Until(due))
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
			}
			if err := t.WriteOpus(p); err != nil {
				return err
			}
			due = due.Add(OpusDuration(p))
		}
	}
}

func prefetch(ctx context.Context, r io.Reader) (<-chan []byte, <-chan error) {
	packets, failed := make(chan []byte, playAhead), make(chan error, 1)
	go func() {
		defer close(packets)
		src := newOggPackets(r)
		for {
			p, err := src.next()
			if err != nil {
				if errors.Is(err, io.EOF) {
					err = nil
				}
				failed <- err
				return
			}
			select {
			case packets <- p:
			case <-ctx.Done():
				failed <- ctx.Err()
				return
			}
		}
	}()
	return packets, failed
}

// waitReady gives a call that just began the time to set up its encryption.
func (c *Conn) waitReady(ctx context.Context) {
	r, ok := c.Room().(interface{ waitReady(context.Context) error })
	if !ok {
		return
	}
	ctx, stop := context.WithTimeout(ctx, readyWait)
	defer stop()
	_ = r.waitReady(ctx)
}

// PlayFile plays an Ogg Opus file with Play.
func (c *Conn) PlayFile(ctx context.Context, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return c.Play(ctx, f)
}
