package media

import (
	"sync"
	"time"
)

const (
	eventsMax      = 512
	eventsBytesMax = 32 << 20
)

// event is a received frame, or a call.
type event struct {
	call   func()
	remote *remote
	frame  Frame
	parts  [][]byte
}

func (e *event) size() int {
	n := 0
	for _, p := range e.parts {
		n += len(p)
	}
	return n
}

// deliverer decrypts the frames and runs the callbacks one at a time, apart from the receive loop.
type deliverer struct {
	p    *Plane
	mu   sync.Mutex
	list []event
	size int
	wake chan struct{}
}

func (d *deliverer) push(e event) bool {
	n := e.size()
	d.mu.Lock()
	full := e.call == nil && (len(d.list) >= eventsMax || d.size+n > eventsBytesMax) || len(d.list) >= 2*eventsMax
	if !full {
		d.list = append(d.list, e)
		d.size += n
	}
	d.mu.Unlock()
	if !full {
		select {
		case d.wake <- struct{}{}:
		default:
		}
	}
	return !full
}

func (d *deliverer) run() {
	for {
		d.mu.Lock()
		list := d.list
		d.list, d.size = nil, 0
		d.mu.Unlock()
		for i := range list {
			select {
			case <-d.p.ctx.Done():
				return
			default:
			}
			if e := &list[i]; e.call != nil {
				e.call()
			} else {
				d.deliver(e)
			}
			list[i] = event{}
		}
		if len(list) > 0 {
			continue
		}
		select {
		case <-d.wake:
		case <-d.p.ctx.Done():
			return
		}
	}
}

func (d *deliverer) deliver(e *event) {
	r, f := e.remote, &e.frame
	if r.gone.Load() || r.broken && !f.Keyframe {
		return
	}
	data := e.parts[0]
	var err error
	if f.Codec.Video() {
		data, err = depacketize(f.Codec, e.parts)
	}
	if err == nil && d.p.cfg.Opener != nil {
		if data, err = d.p.cfg.Opener.Open(r.SSRC, f.Codec, data); err != nil {
			d.p.counters.undecryptable.Add(1)
		}
	}
	if err != nil {
		if d.p.log != nil {
			d.p.log.Debug("media: dropped a received frame", "ssrc", r.SSRC, "codec", f.Codec, "error", err)
		}
		if f.Codec.Video() {
			r.broken = true
			d.p.RequestKeyframe(r.SSRC)
		}
		return
	}
	r.broken = false
	if f.Codec == AV1 {
		data = sizeAV1(data)
	}
	f.Data = data
	d.p.counters.frames.Add(1)
	if d.p.cfg.OnFrame != nil {
		d.p.cfg.OnFrame(r.SSRC, *f)
	}
}

func (p *Plane) deliverFrame(r *remote, f Frame, parts [][]byte, now time.Time) bool {
	f.Received = now
	if p.deliver.push(event{remote: r, frame: f, parts: parts}) {
		return true
	}
	p.counters.overflow.Add(1)
	return false
}
