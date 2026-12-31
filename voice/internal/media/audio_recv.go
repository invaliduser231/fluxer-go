package media

import "time"

const (
	audioHeldMax = 64
	audioStep    = 960
	audioFrame   = 20 * time.Millisecond
)

type audioPacket struct {
	timestamp uint32
	payload   []byte
	at        time.Time
	level     uint8
	hasLevel  bool
	lost      int
}

// audioReceiver puts the frames of one speaker in order. A gap holds later frames back until the
// repeated copy or a late packet fills it, or until the wait is over.
type audioReceiver struct {
	sequence unwrapper[uint16]
	next     int64
	started  bool
	held     map[int64]audioPacket
	gapAt    time.Time
	stale    int64
}

func (a *audioReceiver) push(p *rtpPacket, now time.Time) error {
	primary, previous := p.payload, []byte(nil)
	if p.payloadType == payloadRED {
		var err error
		if primary, previous, err = splitRED(p.payload); err != nil {
			return err
		}
	}
	if len(primary) == 0 {
		return errRED
	}
	x := a.sequence.unwrap(p.sequence)
	if a.started && x <= a.next-audioHeldMax {
		// Two packets in a row from far behind mean that the sender started over.
		if a.stale != x-1 {
			a.stale = x
			return nil
		}
		*a = audioReceiver{}
		x = a.sequence.unwrap(p.sequence)
	}
	if !a.started {
		a.started, a.next, a.held, a.stale = true, x, make(map[int64]audioPacket), -1<<62
	}
	packet := audioPacket{timestamp: p.timestamp, payload: primary, at: now}
	if level := p.extension(extAudioLevel); len(level) == 1 {
		packet.level, packet.hasLevel = level[0]&0x7F, true
	}
	a.hold(x, packet)
	if previous != nil {
		a.hold(x-1, audioPacket{timestamp: p.timestamp - audioStep, payload: previous, at: now})
	}
	return nil
}

func (a *audioReceiver) hold(x int64, p audioPacket) {
	if _, dup := a.held[x]; !dup && x >= a.next {
		a.held[x] = p
	}
}

// pop returns the frames that can be delivered now.
func (a *audioReceiver) pop(now time.Time, wait time.Duration) []audioPacket {
	var out []audioPacket
	lost := 0
	for len(a.held) > 0 {
		if p, ok := a.held[a.next]; ok {
			p.lost, lost = lost, 0
			out = append(out, p)
			delete(a.held, a.next)
			a.next++
			a.gapAt = time.Time{}
			continue
		}
		if a.gapAt.IsZero() {
			a.gapAt = now
		}
		if now.Sub(a.gapAt) < wait && len(a.held) < audioHeldMax {
			break
		}
		first := int64(1<<62 - 1)
		for x := range a.held {
			first = min(first, x)
		}
		lost = int(first - a.next)
		a.next = first
	}
	return out
}
