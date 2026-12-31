package media

import (
	"encoding/binary"
	"math"
	"time"
)

const (
	fecHeaderLen  = 17
	fecSpanMax    = 48
	fecWindow     = 128
	fecPendingMax = 32
	fecFramesMax  = 6
	fecPacketsMin = 4

	fecRTTMin  = 20 * time.Millisecond
	fecLossMin = 0.001
	fecWindows = 10
)

// fecItem is what one packet contributes to the parity of a FEC packet.
type fecItem struct {
	sequence  uint16
	flags     byte
	timestamp uint32
	body      []byte
}

func newFECItem(p *rtpPacket) fecItem {
	item := fecItem{sequence: p.sequence, flags: p.payloadType, timestamp: p.timestamp}
	if p.marker {
		item.flags |= 0x80
	}
	body := make([]byte, 1, 1+extensionsMax*extensionLenMax+len(p.payload))
	for _, e := range p.extensions {
		if e.id != extTransportCC {
			body = appendExtensions(body, []extension{e})
		}
	}
	body[0] = byte(len(body) - 1)
	item.body = append(body, p.payload...)
	return item
}

func (i *fecItem) packet(ssrc uint32) (*rtpPacket, error) {
	if len(i.body) == 0 || 1+int(i.body[0]) >= len(i.body) {
		return nil, errRTP
	}
	split := 1 + int(i.body[0])
	exts, err := parseExtensions(i.body[1:split])
	if err != nil {
		return nil, err
	}
	return &rtpPacket{
		payloadType: i.flags & 0x7F, marker: i.flags&0x80 != 0, sequence: i.sequence,
		timestamp: i.timestamp, ssrc: ssrc, extensions: exts, payload: i.body[split:],
	}, nil
}

// fecParity is the payload of a FEC packet.
type fecParity struct {
	base      uint16
	count     int
	mask      uint64 // bit 0 is the first sequence number, unlike the protocol documentation says
	flags     byte
	timestamp uint32
	length    uint16
	body      []byte
}

func (p *fecParity) covers(i int) bool { return p.mask>>i&1 != 0 }

func (p *fecParity) xor(item *fecItem) {
	p.flags ^= item.flags
	p.timestamp ^= item.timestamp
	p.length ^= uint16(len(item.body))
	if n := len(item.body) - len(p.body); n > 0 {
		p.body = append(p.body, make([]byte, n)...)
	}
	for i, b := range item.body {
		p.body[i] ^= b
	}
}

func (p *fecParity) marshal() []byte {
	b := binary.BigEndian.AppendUint16(make([]byte, 0, fecHeaderLen+len(p.body)), p.base)
	b = append(b, byte(p.count), 0)
	b = binary.BigEndian.AppendUint16(b, uint16(p.mask>>32))
	b = binary.BigEndian.AppendUint32(b, uint32(p.mask))
	b = append(b, p.flags)
	b = binary.BigEndian.AppendUint32(b, p.timestamp)
	b = binary.BigEndian.AppendUint16(b, p.length)
	return append(b, p.body...)
}

func parseFEC(b []byte) (*fecParity, error) {
	if len(b) <= fecHeaderLen {
		return nil, errPayload
	}
	p := &fecParity{
		base: be16(b), count: int(b[2]), mask: uint64(be16(b[4:]))<<32 | uint64(be32(b[6:])),
		flags: b[10], timestamp: be32(b[11:]), length: be16(b[15:]), body: append([]byte(nil), b[17:]...),
	}
	if p.count < 1 || p.count > fecSpanMax || p.mask == 0 || p.mask>>p.count != 0 {
		return nil, errPayload
	}
	return p, nil
}

type fecParams struct {
	loss     float64
	residual float64
	frames   int
}

// fecEncoder collects delta frame packets and emits parity for them.
type fecEncoder struct {
	params *fecParams
	items  []fecItem
	frames int
}

func (e *fecEncoder) reset() { e.items, e.frames = e.items[:0], 0 }

// push adds a sent packet and returns the FEC payloads that became due.
func (e *fecEncoder) push(p *rtpPacket, params *fecParams) []*fecParity {
	if n := len(e.items); n > 0 && e.items[n-1].sequence+1 != p.sequence {
		e.reset()
	}
	if len(e.items) == 0 {
		e.params = params
	}
	if e.params == nil {
		return nil
	}
	e.items = append(e.items, newFECItem(p))
	if p.marker {
		e.frames++
	}
	due := p.marker && (e.frames >= e.params.frames || len(e.items) >= fecPacketsMin)
	if !due && len(e.items) < fecSpanMax {
		return nil
	}
	defer e.reset()
	rows := fecRows(len(e.items), e.params.loss, e.params.residual)
	out := make([]*fecParity, rows)
	for i := range out {
		out[i] = &fecParity{base: e.items[0].sequence, count: len(e.items)}
		for j := i; j < len(e.items); j += rows {
			out[i].mask |= 1 << j
			out[i].xor(&e.items[j])
		}
	}
	return out
}

// fecRows returns the smallest number of interleaved parity packets that keeps the chance of an
// unrepaired loss below residual, at most one for every two packets.
func fecRows(packets int, loss, residual float64) int {
	if loss < fecLossMin || 1-math.Pow(1-loss, float64(packets)) <= residual {
		return 0
	}
	loss = min(loss, 0.5)
	most := (packets + 1) / 2
	for rows := 1; rows < most; rows++ {
		ok := 1.0
		for row := range rows {
			n := float64((packets-row+rows-1)/rows + 1)
			ok *= math.Pow(1-loss, n) + n*loss*math.Pow(1-loss, n-1)
		}
		if 1-ok <= residual {
			return rows
		}
	}
	return most
}

// lossHistory keeps the worst loss of each of the last ten seconds.
type lossHistory struct {
	start          time.Time
	lost, received int
	peaks          [fecWindows]float64
	next           int
}

func (h *lossHistory) observe(now time.Time, received, lost int) {
	if h.start.IsZero() {
		h.start = now
	}
	h.received += received
	h.lost += lost
	for now.Sub(h.start) >= time.Second {
		h.peaks[h.next] = 0
		if total := h.lost + h.received; total > 0 {
			h.peaks[h.next] = float64(h.lost) / float64(total)
		}
		h.next = (h.next + 1) % fecWindows
		h.lost, h.received = 0, 0
		h.start = h.start.Add(time.Second)
		if now.Sub(h.start) > fecWindows*time.Second {
			*h = lossHistory{start: now}
		}
	}
}

func (h *lossHistory) worst() float64 {
	w := float64(h.lost) / float64(max(h.lost+h.received, 100))
	for _, p := range h.peaks {
		w = max(w, p)
	}
	return w
}

// params returns nil while a retransmission is as good as FEC.
func (h *lossHistory) params(rtt time.Duration, frameRate float64) *fecParams {
	loss := h.worst()
	if rtt < fecRTTMin || loss < fecLossMin {
		return nil
	}
	return &fecParams{
		loss:     loss,
		residual: min(max(0.002/rtt.Seconds(), 0.01), 0.1),
		frames:   min(max(int(frameRate*rtt.Seconds()), 1), fecFramesMax),
	}
}

// fecDecoder rebuilds lost packets of one stream.
type fecDecoder struct {
	unwrap  unwrapper[uint16]
	items   map[int64]*fecItem
	pending []pendingFEC
}

type pendingFEC struct {
	base   int64
	parity *fecParity
}

// media records a packet and returns the packets it made recoverable.
func (d *fecDecoder) media(p *rtpPacket) []*rtpPacket {
	x := d.unwrap.unwrap(p.sequence)
	if d.items == nil {
		d.items = make(map[int64]*fecItem)
	}
	if d.items[x] != nil || x <= d.unwrap.last-fecWindow {
		return nil
	}
	item := newFECItem(p)
	d.items[x] = &item
	d.trim()
	return d.recover(p.ssrc)
}

func (d *fecDecoder) parity(ssrc uint32, body []byte) ([]*rtpPacket, error) {
	p, err := parseFEC(body)
	if err != nil {
		return nil, err
	}
	if d.items == nil {
		return nil, nil
	}
	if len(d.pending) == fecPendingMax {
		d.pending = d.pending[1:]
	}
	d.pending = append(d.pending, pendingFEC{d.unwrap.peek(p.base), p})
	return d.recover(ssrc), nil
}

func (d *fecDecoder) trim() {
	if len(d.items) <= 2*fecWindow {
		return
	}
	for x := range d.items {
		if x <= d.unwrap.last-fecWindow {
			delete(d.items, x)
		}
	}
}

func (d *fecDecoder) recover(ssrc uint32) []*rtpPacket {
	var out []*rtpPacket
	for again := true; again; {
		again = false
		kept := d.pending[:0]
		for _, f := range d.pending {
			missing, lost := 0, int64(0)
			for i := range f.parity.count {
				if x := f.base + int64(i); f.parity.covers(i) && d.items[x] == nil {
					missing, lost = missing+1, x
				}
			}
			if missing > 1 && f.base > d.unwrap.last-fecWindow {
				kept = append(kept, f)
			}
			if missing != 1 {
				continue
			}
			if p := d.rebuild(f, lost, ssrc); p != nil {
				out = append(out, p)
				again = true
			}
		}
		clear(d.pending[len(kept):])
		d.pending = kept
	}
	return out
}

func (d *fecDecoder) rebuild(f pendingFEC, lost int64, ssrc uint32) *rtpPacket {
	for i := range f.parity.count {
		if x := f.base + int64(i); f.parity.covers(i) && x != lost {
			f.parity.xor(d.items[x])
		}
	}
	n := int(f.parity.length)
	if n > len(f.parity.body) {
		return nil
	}
	item := &fecItem{uint16(lost), f.parity.flags, f.parity.timestamp, f.parity.body[:n]}
	p, err := item.packet(ssrc)
	if err != nil {
		return nil
	}
	d.unwrap.unwrap(item.sequence)
	d.items[lost] = item
	return p
}
