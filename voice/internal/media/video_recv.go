package media

import (
	"slices"
	"time"
)

const (
	videoPacketsMax = 2 * framePacketsMax
	videoBytesMax   = 8 << 20

	nackTriesMax  = 10
	nackBatchMax  = 64
	nackDelay     = 5 * time.Millisecond
	nackGapMax    = 32
	nackScanMax   = 1000
	repairWaitMin = 200 * time.Millisecond
	repairWaitMax = time.Second

	keyframeInterval = 500 * time.Millisecond
)

type videoPacket struct {
	codec     Codec
	timestamp uint32
	marker    bool
	key       bool
	payload   []byte
}

type assembledFrame struct {
	codec     Codec
	timestamp uint32
	key       bool
	lost      int
	payloads  [][]byte
}

type nackState struct {
	found time.Time
	sent  time.Time
	tries int
}

type keyframeSpan struct{ first, last int64 }

// videoReceiver assembles the frames of one video stream. Keyframes arrive on streams of their
// own and share the sequence numbers of the datagrams.
type videoReceiver struct {
	sequence unwrapper[uint16]
	packets  map[int64]*videoPacket
	bytes    int
	started  bool
	ready    bool // the frames before next allow to decode the one at next
	next     int64
	scan     int64
	newest   int64
	released uint32
	any      bool
	lost     int
	gapAt    time.Time
	keys     []keyframeSpan
	keyed    bool // packets of a keyframe came in datagrams
	incoming map[uint32]int
	nacks    map[int64]*nackState
	fec      fecDecoder

	wanted    bool
	requested time.Time
}

func newVideoReceiver() *videoReceiver {
	return &videoReceiver{
		packets: make(map[int64]*videoPacket), incoming: make(map[uint32]int), nacks: make(map[int64]*nackState),
	}
}

func after(a, b uint32) bool { return int32(a-b) > 0 }

func (v *videoReceiver) has(seq uint16) bool {
	x := v.sequence.peek(seq)
	return v.started && (v.packets[x] != nil || v.any && x < v.next)
}

// insert adds a packet and reports whether it was new.
func (v *videoReceiver) insert(seq uint16, p *videoPacket) bool {
	x := v.sequence.unwrap(seq)
	if v.packets[x] != nil || v.any && x < v.next {
		return false
	}
	if len(v.packets) >= videoPacketsMax || v.bytes+len(p.payload) > videoBytesMax {
		v.drop()
		v.lose()
	}
	if !v.started {
		v.started, v.next, v.scan, v.newest = true, x, x, x
	}
	if !v.any {
		v.next = min(v.next, x)
		v.scan = v.next
	}
	v.packets[x] = p
	v.keyed = v.keyed || p.key
	v.bytes += len(p.payload)
	v.newest = max(v.newest, x)
	delete(v.nacks, x)
	if !v.ready {
		v.wanted = true
	}
	return true
}

// insertKeyframe adds the packets of a keyframe stream, which are in order and complete.
func (v *videoReceiver) insertKeyframe(first uint16, packets []*videoPacket) {
	ts := packets[0].timestamp
	if v.any && !after(ts, v.released) {
		return
	}
	x := v.sequence.peek(first)
	if v.any && x < v.next {
		// The sender started its sequence numbers over.
		v.drop()
		v.sequence, v.started, v.any, v.ready = unwrapper[uint16]{}, false, false, false
	}
	if len(v.packets)+len(packets) > videoPacketsMax {
		v.drop()
		v.lose()
	}
	for i, p := range packets {
		v.insert(first+uint16(i), p)
	}
	x = v.sequence.peek(first)
	for i := range packets {
		if v.packets[x+int64(i)] == nil {
			return
		}
	}
	v.keys = append(v.keys, keyframeSpan{x, x + int64(len(packets)) - 1})
}

func (v *videoReceiver) drop() {
	clear(v.packets)
	clear(v.nacks)
	v.keys, v.keyed, v.bytes = nil, false, 0
	v.next, v.scan = v.newest+1, v.newest+1
}

// lose gives up on the frames until the next keyframe.
func (v *videoReceiver) lose() {
	v.ready, v.wanted, v.gapAt = false, true, time.Time{}
}

func (v *videoReceiver) drain(now time.Time) []assembledFrame {
	var out []assembledFrame
	for {
		if v.ready {
			for p := v.packets[v.scan]; p != nil && !p.marker; p = v.packets[v.scan] {
				v.scan++
			}
			if v.packets[v.scan] != nil {
				out = append(out, v.take(v.scan))
				continue
			}
		}
		key, ok := v.nextKeyframe()
		if !ok {
			break
		}
		v.skipTo(key.first)
		v.ready, v.wanted = true, false
		out = append(out, v.take(key.last))
	}
	if !v.ready || v.newest < v.scan {
		v.gapAt = time.Time{}
	} else if v.gapAt.IsZero() || len(out) > 0 {
		v.gapAt = now
	}
	return out
}

// nextKeyframe returns the latest complete keyframe that has not been passed.
func (v *videoReceiver) nextKeyframe() (keyframeSpan, bool) {
	v.keys = slices.DeleteFunc(v.keys, func(k keyframeSpan) bool { return v.any && k.first < v.next })
	if n := len(v.keys); n > 0 {
		return v.keys[n-1], true
	}
	if v.ready || !v.keyed {
		return keyframeSpan{}, false
	}
	return v.scanKeyframe()
}

// scanKeyframe finds a keyframe that came in datagrams, between two known frame ends.
func (v *videoReceiver) scanKeyframe() (keyframeSpan, bool) {
	for x, p := range v.packets {
		if !p.key {
			continue
		}
		first, last := x, x
		for q := v.packets[first-1]; q != nil && !q.marker; q = v.packets[first-1] {
			first--
		}
		for q := v.packets[last]; q != nil && !q.marker; q = v.packets[last] {
			last++
		}
		if v.packets[first-1] != nil && v.packets[last] != nil {
			return keyframeSpan{first, last}, true
		}
	}
	return keyframeSpan{}, false
}

func (v *videoReceiver) skipTo(x int64) {
	if v.any && x > v.next {
		v.lost++
	}
	for y, p := range v.packets {
		if y < x {
			v.bytes -= len(p.payload)
			delete(v.packets, y)
		}
	}
	for y := range v.nacks {
		if y < x {
			delete(v.nacks, y)
		}
	}
	v.next, v.scan = x, x
}

func (v *videoReceiver) take(last int64) assembledFrame {
	head := v.packets[v.next]
	f := assembledFrame{codec: head.codec, timestamp: head.timestamp, lost: v.lost}
	for x := v.next; x <= last; x++ {
		p := v.packets[x]
		f.payloads = append(f.payloads, p.payload)
		f.key = f.key || p.key
		v.bytes -= len(p.payload)
		delete(v.packets, x)
	}
	v.next, v.scan = last+1, last+1
	v.any, v.released, v.lost = true, f.timestamp, 0
	v.keyed = false
	return f
}

func repairWait(rtt time.Duration) time.Duration {
	return min(max(rtt*nackTriesMax, repairWaitMin), repairWaitMax)
}

// expire gives up on a gap that was not repaired in time.
func (v *videoReceiver) expire(now time.Time, wait time.Duration) {
	if v.ready && !v.gapAt.IsZero() && now.Sub(v.gapAt) >= wait {
		v.lost++
		v.lose()
	}
}

// missing returns the sequence numbers to request again.
func (v *videoReceiver) missing(now time.Time, rtt time.Duration) []uint16 {
	if !v.ready || v.newest-v.scan > nackScanMax {
		return nil
	}
	var out []uint16
	before := v.released
	for x := v.scan; x < v.newest && len(out) < nackBatchMax; x++ {
		if p := v.packets[x]; p != nil {
			before = p.timestamp
			continue
		}
		end := x
		for v.packets[end] == nil {
			end++
		}
		if !v.covered(before, v.packets[end].timestamp) {
			delay := nackDelay
			if end-x > nackGapMax {
				delay = max(rtt, 4*nackDelay)
			}
			out = v.request(out, x, end, now, delay, max(rtt, 2*nackDelay)+nackDelay)
		}
		x = end - 1
	}
	return out
}

// covered reports whether a keyframe that is still arriving belongs between two timestamps.
func (v *videoReceiver) covered(before, behind uint32) bool {
	for ts := range v.incoming {
		if (!v.any || after(ts, before)) && !after(ts, behind) {
			return true
		}
	}
	return false
}

func (v *videoReceiver) request(out []uint16, from, to int64, now time.Time, delay, again time.Duration) []uint16 {
	for x := from; x < to && len(out) < nackBatchMax; x++ {
		n := v.nacks[x]
		if n == nil {
			n = &nackState{found: now}
			v.nacks[x] = n
		}
		if n.tries >= nackTriesMax || now.Sub(n.found) < delay || n.tries > 0 && now.Sub(n.sent) < again {
			continue
		}
		n.tries++
		n.sent = now
		out = append(out, uint16(x))
	}
	return out
}

// keyframeDue reports whether a keyframe request has to be sent now.
func (v *videoReceiver) keyframeDue(now time.Time) bool {
	if !v.wanted || len(v.incoming) > 0 || now.Sub(v.requested) < keyframeInterval {
		return false
	}
	v.wanted, v.requested = false, now
	return true
}
