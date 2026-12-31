package media

import (
	"time"

	"github.com/pion/rtcp"
)

// ntpEpoch is the start of the NTP time scale.
var ntpEpoch = time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)

func toNTP(t time.Time) uint64 {
	sec := uint64(t.Unix() - ntpEpoch.Unix())
	return sec<<32 | uint64(t.Nanosecond())<<32/1e9
}

func fromNTP(v uint64) time.Time {
	return time.Unix(ntpEpoch.Unix()+int64(v>>32), int64(v&0xFFFFFFFF*1e9>>32)).UTC()
}

// reception keeps the statistics of one remote stream for the receiver reports and maps its
// timestamps to the clock of the sender.
type reception struct {
	clock    int64
	sequence unwrapper[uint16]
	first    int64
	received int64
	expected int64
	counted  int64
	transit  int64
	jitter   int64 // scaled by 16

	reportNTP  uint64
	reportRTP  uint32
	reportedAt time.Time
}

func (r *reception) observe(seq uint16, timestamp uint32, at time.Duration) {
	started := r.sequence.started
	x := r.sequence.unwrap(seq)
	if !started {
		r.first = x
	}
	r.received++
	transit := int64(uint32(int64(at)*(r.clock/1000)/1e6) - timestamp)
	if started {
		d := int64(int32(transit - r.transit))
		r.jitter += max(d, -d) - (r.jitter+8)>>4
	}
	r.transit = transit
}

func (r *reception) senderReport(ntp uint64, rtp uint32, now time.Time) {
	r.reportNTP, r.reportRTP, r.reportedAt = ntp, rtp, now
}

// capture returns the capture time of a timestamp, or the zero time without a sender report.
func (r *reception) capture(timestamp uint32) time.Time {
	if r.reportedAt.IsZero() {
		return time.Time{}
	}
	ticks := int64(int32(timestamp - r.reportRTP))
	return fromNTP(r.reportNTP).Add(time.Duration(ticks * int64(time.Second) / r.clock))
}

func (r *reception) report(ssrc uint32, now time.Time) rtcp.ReceptionReport {
	out := rtcp.ReceptionReport{SSRC: ssrc, LastSequenceNumber: uint32(r.sequence.last), Jitter: uint32(r.jitter >> 4)}
	expected := r.sequence.last - r.first + 1
	interval, got := expected-r.expected, r.received-r.counted
	r.expected, r.counted = expected, r.received
	if interval > 0 && got < interval {
		out.FractionLost = uint8(min((interval-got)<<8/interval, 255))
	}
	out.TotalLost = uint32(min(max(expected-r.received, 0), 1<<23-1))
	if !r.reportedAt.IsZero() {
		out.LastSenderReport = uint32(r.reportNTP >> 16)
		out.Delay = uint32(now.Sub(r.reportedAt) * 65536 / time.Second)
	}
	return out
}
