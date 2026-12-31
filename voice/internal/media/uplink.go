package media

import (
	"encoding/binary"
	"math/rand/v2"
	"sync"
	"time"
)

const (
	realtimeMax = 64
	pacedMax    = 2 * framePacketsMax
	repairMax   = 512
	sentWindow  = 1 << 13

	paceInterval   = 5 * time.Millisecond
	paceDrain      = 100 * time.Millisecond
	repairWindow   = 500 * time.Millisecond
	pacingHeadroom = 2.5
)

type outgoing struct {
	datagram []byte
	ccOffset int // of the transport-wide sequence number, 0 without one
	queued   time.Time
}

func newOutgoing(kind byte, p *rtpPacket) outgoing {
	o := outgoing{datagram: make([]byte, 1, 1+rtpHeaderLen+extensionsLen(p.extensions)+len(p.payload))}
	o.datagram[0] = kind
	o.datagram = appendRTP(o.datagram, p)
	at := 1 + rtpHeaderLen + 4
	for _, e := range p.extensions {
		if e.id == extTransportCC {
			o.ccOffset = at + 1
		}
		at += 1 + len(e.value)
	}
	return o
}

type sentState uint8

const (
	sentUnknown sentState = iota
	sentPending
	sentLost
	sentReceived
)

type sentPacket struct {
	sequence int64
	at       time.Time
	size     int
	state    sentState
}

// uplink schedules the outgoing datagrams: audio and feedback first, then repairs, then video at
// the paced rate.
type uplink struct {
	t     *Transport
	epoch time.Time
	wake  chan struct{}

	mu        sync.Mutex
	realtime  []outgoing
	repairs   []outgoing
	paced     []outgoing
	pacedLen  int
	budget    float64
	budgetAt  time.Time
	repaired  int
	repairEnd time.Time

	sequence int64
	sent     [sentWindow]sentPacket
	estimate *estimator
	breaker  breaker
	losses   lossHistory
	rtt      time.Duration
	arrived  time.Duration
	hasBase  bool
	packets  uint64
	lost     uint64
	dropped  uint64
}

func newUplink(t *Transport, epoch time.Time) *uplink {
	return &uplink{
		t: t, epoch: epoch, wake: make(chan struct{}, 1), sequence: rand.Int64N(1 << 16),
		estimate: newEstimator(), budgetAt: epoch,
	}
}

func (u *uplink) signal() {
	select {
	case u.wake <- struct{}{}:
	default:
	}
}

// sendRealtime queues a datagram ahead of all video. The oldest one makes room when the
// connection is blocked.
func (u *uplink) sendRealtime(o outgoing) {
	u.mu.Lock()
	if len(u.realtime) >= realtimeMax {
		u.realtime = u.realtime[1:]
		u.dropped++
	}
	u.realtime = append(u.realtime, o)
	u.mu.Unlock()
	u.signal()
}

// sendPaced queues the packets of a frame, all or none.
func (u *uplink) sendPaced(frame []outgoing) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.paced)+len(frame) > pacedMax {
		u.dropped += uint64(len(frame))
		return false
	}
	now := time.Now()
	for i := range frame {
		frame[i].queued = now
		u.pacedLen += len(frame[i].datagram)
	}
	u.paced = append(u.paced, frame...)
	u.signal()
	return true
}

// sendRepair queues a retransmission while they stay below the estimated rate.
func (u *uplink) sendRepair(o outgoing) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	now := time.Now()
	if now.After(u.repairEnd) {
		u.repairEnd, u.repaired = now.Add(repairWindow), 0
	}
	limit := int(u.estimate.rate / 8 * repairWindow.Seconds())
	if len(u.repairs) >= repairMax || u.repaired > 0 && u.repaired+len(o.datagram) > limit {
		return false
	}
	u.repaired += len(o.datagram)
	o.queued = now
	u.repairs = append(u.repairs, o)
	u.signal()
	return true
}

// rate returns the pacing rate in bytes per second. A backlog is sent within paceDrain.
func (u *uplink) rate() float64 {
	return max(u.estimate.rate*pacingHeadroom/8, float64(u.pacedLen)/paceDrain.Seconds())
}

// take returns the next datagram, or the time until there may be one.
func (u *uplink) take(now time.Time) (outgoing, time.Duration, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.realtime) > 0 {
		o := u.realtime[0]
		u.realtime = u.realtime[1:]
		u.stamp(&o, now)
		return o, 0, true
	}
	if len(u.repairs)+len(u.paced) == 0 {
		return outgoing{}, 0, false
	}
	rate := u.rate()
	u.budget = min(u.budget+rate*now.Sub(u.budgetAt).Seconds(), rate*paceInterval.Seconds())
	u.budgetAt = now
	if u.budget < 0 {
		wait := time.Duration(-u.budget / rate * float64(time.Second))
		return outgoing{}, max(wait, time.Millisecond), false
	}
	var o outgoing
	if len(u.repairs) > 0 {
		o, u.repairs = u.repairs[0], u.repairs[1:]
	} else {
		o, u.paced = u.paced[0], u.paced[1:]
		u.pacedLen -= len(o.datagram)
	}
	u.budget -= float64(len(o.datagram))
	u.stamp(&o, now)
	return o, 0, true
}

func (u *uplink) stamp(o *outgoing, now time.Time) {
	if o.ccOffset == 0 {
		return
	}
	binary.BigEndian.PutUint16(o.datagram[o.ccOffset:], uint16(u.sequence))
	u.sent[u.sequence%sentWindow] = sentPacket{u.sequence, now, len(o.datagram), sentPending}
	u.sequence++
	u.packets++
	u.breaker.sent(now)
}

// run sends until the transport ends or stop is closed.
func (u *uplink) run(stop <-chan struct{}) {
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		o, wait, ok := u.take(time.Now())
		if ok {
			_ = u.t.sendDatagram(o.datagram)
			select {
			case <-stop:
				return
			case <-u.t.conn.Context().Done():
				return
			default:
			}
			continue
		}
		var paced <-chan time.Time
		if wait > 0 {
			timer.Reset(wait)
			paced = timer.C
		}
		select {
		case <-paced:
		case <-u.wake:
		case <-stop:
			return
		case <-u.t.conn.Context().Done():
			return
		}
	}
}

// feedback applies a transport-wide feedback packet.
func (u *uplink) feedback(now time.Time, statuses []twccStatus) {
	u.mu.Lock()
	defer u.mu.Unlock()
	received, lost := 0, 0
	newest := u.sequence - 1
	for _, s := range statuses {
		x := newest - int64(uint16(newest)-s.sequence)
		if x < 0 {
			continue
		}
		p := &u.sent[x%sentWindow]
		if p.sequence != x || p.state == sentUnknown || p.state == sentReceived {
			continue
		}
		switch {
		case s.received:
			if p.state == sentLost {
				u.lost--
			}
			p.state = sentReceived
			received++
			u.estimate.ack(now, p.at, u.arrival(s.at), u.epoch, p.size)
		case p.state == sentPending:
			p.state = sentLost
			lost++
			u.lost++
			u.estimate.lose()
		}
	}
	u.estimate.update(now, u.rtt)
	u.breaker.feedback(now, received, lost)
	u.losses.observe(now, received, lost)
}

// arrival turns the wrapping 24-bit reference clock of the receiver into a steady time.
func (u *uplink) arrival(at time.Duration) time.Duration {
	const wrap = twccReference << 24
	if !u.hasBase {
		u.hasBase, u.arrived = true, at
		return at
	}
	delta := (at - u.arrived%wrap + wrap + wrap/2) % wrap
	u.arrived += delta - wrap/2
	return u.arrived
}

func (u *uplink) setRTT(rtt time.Duration) {
	u.mu.Lock()
	u.rtt = rtt
	u.mu.Unlock()
}

func (u *uplink) fecParams(frameRate float64) *fecParams {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.losses.params(u.rtt, frameRate)
}

func (u *uplink) tripped(now time.Time) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.breaker.tripped(now)
}

func (u *uplink) stats() Stats {
	u.mu.Lock()
	defer u.mu.Unlock()
	return Stats{
		SendBitrate: u.estimate.bitrate(), RTT: u.rtt, Loss: u.estimate.lossShare,
		PacketsSent: u.packets, PacketsLost: u.lost, PacketsDropped: u.dropped,
	}
}
