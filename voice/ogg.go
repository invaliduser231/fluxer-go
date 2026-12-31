package voice

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"time"
)

var errOgg = errors.New("voice: not an Ogg Opus stream")

// oggPackets reads the audio packets of an Ogg Opus stream.
type oggPackets struct {
	r       *bufio.Reader
	segs    []byte
	started bool
	partial []byte
}

func newOggPackets(r io.Reader) *oggPackets { return &oggPackets{r: bufio.NewReader(r)} }

func (o *oggPackets) page() error {
	var h [27]byte
	if _, err := io.ReadFull(o.r, h[:]); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) && !o.started {
			return errOgg
		}
		return err
	}
	if string(h[:4]) != "OggS" {
		return errOgg
	}
	o.segs = make([]byte, h[26])
	_, err := io.ReadFull(o.r, o.segs)
	return err
}

func (o *oggPackets) raw() ([]byte, error) {
	for {
		for len(o.segs) > 0 {
			n := int(o.segs[0])
			o.segs = o.segs[1:]
			start := len(o.partial)
			o.partial = append(o.partial, make([]byte, n)...)
			if _, err := io.ReadFull(o.r, o.partial[start:]); err != nil {
				return nil, err
			}
			if n < 255 {
				p := o.partial
				o.partial = nil
				return p, nil
			}
		}
		if err := o.page(); err != nil {
			return nil, err
		}
	}
}

// next returns the next audio packet. Header packets of the stream, and of streams chained after
// it, are skipped.
func (o *oggPackets) next() ([]byte, error) {
	for {
		p, err := o.raw()
		if err != nil {
			return nil, err
		}
		switch {
		case bytes.HasPrefix(p, []byte("OpusHead")):
			o.started = true
		case !o.started:
			return nil, errOgg
		case bytes.HasPrefix(p, []byte("OpusTags")) || len(p) == 0:
		default:
			return p, nil
		}
	}
}

// OggWriter writes Opus packets as an Ogg Opus stream, for example to record a Track.
type OggWriter struct {
	w       io.Writer
	granule uint64
	page    uint32
}

const oggSerial = 0x666c7578

// NewOggWriter writes the stream headers to w and returns a writer for the packets.
func NewOggWriter(w io.Writer) (*OggWriter, error) {
	o := &OggWriter{w: w}
	head := append([]byte("OpusHead"), 1, 2, 0, 0, 0x80, 0xbb, 0, 0, 0, 0, 0)
	if err := o.write(head, 2, 0); err != nil {
		return nil, err
	}
	tags := binary.LittleEndian.AppendUint32([]byte("OpusTags"), uint32(len("fluxer-go")))
	tags = append(tags, "fluxer-go"...)
	return o, o.write(append(tags, 0, 0, 0, 0), 0, 0)
}

// WriteOpus appends one Opus packet.
func (o *OggWriter) WriteOpus(p []byte) error {
	d := OpusDuration(p)
	if d == 0 {
		return ErrOpusPacket
	}
	o.granule += uint64(d * 48000 / time.Second)
	return o.write(p, 0, o.granule)
}

func (o *OggWriter) write(p []byte, kind byte, granule uint64) error {
	segs := len(p)/255 + 1
	if segs > 255 {
		return ErrOpusPacket
	}
	b := append([]byte("OggS\x00"), kind)
	b = binary.LittleEndian.AppendUint64(b, granule)
	b = binary.LittleEndian.AppendUint32(b, oggSerial)
	b = binary.LittleEndian.AppendUint32(b, o.page)
	b = append(b, 0, 0, 0, 0, byte(segs))
	for range segs - 1 {
		b = append(b, 255)
	}
	b = append(append(b, byte(len(p)%255)), p...)
	binary.LittleEndian.PutUint32(b[22:], oggChecksum(b))
	o.page++
	_, err := o.w.Write(b)
	return err
}

func oggChecksum(b []byte) uint32 {
	var crc uint32
	for _, v := range b {
		crc ^= uint32(v) << 24
		for range 8 {
			if crc&(1<<31) != 0 {
				crc = crc<<1 ^ 0x04c11db7
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}
