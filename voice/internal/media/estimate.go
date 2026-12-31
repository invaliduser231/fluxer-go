package media

import (
	"math"
	"time"
)

const (
	estimateInitial = 2_500_000
	estimateMin     = 100_000
	estimateMax     = 100_000_000

	estimateWindow   = 500 * time.Millisecond
	estimateInterval = 200 * time.Millisecond
	queueDelayHigh   = 60 * time.Millisecond
	baseDelayWindow  = 10 * time.Second
)

// estimator derives the uplink capacity from loss, from the growth of the one-way delay and from
// the rate that arrived.
type estimator struct {
	rate    float64
	acked   []ackedPacket
	bytes   int
	changed time.Time
	reduced time.Time

	base      time.Duration
	baseAt    time.Time
	nextBase  time.Duration
	queue     time.Duration
	measured  bool
	lost      int
	received  int
	seenAny   bool
	lossShare float64
}

type ackedPacket struct {
	at   time.Time
	size int
}

func newEstimator() *estimator { return &estimator{rate: estimateInitial} }

func (e *estimator) ack(now, sent time.Time, arrived time.Duration, epoch time.Time, size int) {
	e.received++
	e.bytes += size
	e.acked = append(e.acked, ackedPacket{now, size})
	delay := arrived - sent.Sub(epoch)
	if !e.measured {
		e.measured, e.base, e.nextBase, e.baseAt = true, delay, delay, now
	}
	if now.Sub(e.baseAt) > baseDelayWindow {
		e.base, e.nextBase, e.baseAt = e.nextBase, delay, now
	}
	e.base, e.nextBase = min(e.base, delay), min(e.nextBase, delay)
	e.queue += (delay - e.base - e.queue) / 16
}

func (e *estimator) lose() { e.lost++ }

// ackedRate returns the rate that arrived during the last window.
func (e *estimator) ackedRate(now time.Time) float64 {
	drop := 0
	for drop < len(e.acked) && now.Sub(e.acked[drop].at) > estimateWindow {
		e.bytes -= e.acked[drop].size
		drop++
	}
	e.acked = e.acked[drop:]
	return float64(e.bytes) * 8 / estimateWindow.Seconds()
}

func (e *estimator) update(now time.Time, rtt time.Duration) {
	if e.changed.IsZero() {
		e.changed = now
	}
	elapsed := now.Sub(e.changed)
	if elapsed < estimateInterval {
		return
	}
	acked := e.ackedRate(now)
	if total := e.lost + e.received; total > 0 {
		e.lossShare += (float64(e.lost)/float64(total) - e.lossShare) / 2
		e.seenAny = true
	}
	congested := e.queue > queueDelayHigh || e.lossShare > 0.1
	switch {
	case congested && now.Sub(e.reduced) > max(rtt, estimateInterval)+estimateInterval:
		// What arrives while the network is full is its capacity.
		e.rate = min(e.rate, max(acked, e.rate/2)*0.85)
		e.reduced = now
	case !congested && e.lossShare < 0.02 && acked > e.rate/2:
		e.rate *= math.Pow(1.08, min(elapsed.Seconds(), 1))
	}
	e.rate = min(max(e.rate, estimateMin), estimateMax)
	e.lost, e.received, e.changed = 0, 0, now
}

// bitrate returns the estimate, zero before the first feedback.
func (e *estimator) bitrate() int {
	if !e.seenAny {
		return 0
	}
	return int(e.rate)
}

const (
	breakerSilence     = 5 * time.Second
	breakerLossSpan    = 10 * time.Second
	breakerInterval    = time.Second
	breakerPacketsMin  = 10
	breakerLossPercent = 50
)

// breaker is the media circuit breaker of RFC 8083.
type breaker struct {
	armed          bool
	waiting        time.Time
	unanswered     int
	start          time.Time
	received, lost int
	lossy          time.Time
}

func (b *breaker) sent(now time.Time) {
	if !b.armed {
		return
	}
	if b.waiting.IsZero() {
		b.waiting = now
	}
	b.unanswered++
}

func (b *breaker) feedback(now time.Time, received, lost int) {
	b.armed, b.waiting, b.unanswered = true, time.Time{}, 0
	if b.start.IsZero() {
		b.start = now
	}
	b.received += received
	b.lost += lost
	if now.Sub(b.start) < breakerInterval {
		return
	}
	if total := b.received + b.lost; total >= breakerPacketsMin {
		if b.lost*100 <= total*breakerLossPercent {
			b.lossy = time.Time{}
		} else if b.lossy.IsZero() {
			b.lossy = b.start
		}
	}
	b.start, b.received, b.lost = now, 0, 0
}

// tripped ignores the silence after a stream that ended with a few lost packets.
func (b *breaker) tripped(now time.Time) bool {
	return b.unanswered >= breakerPacketsMin && now.Sub(b.waiting) >= breakerSilence ||
		!b.lossy.IsZero() && now.Sub(b.lossy) >= breakerLossSpan
}
