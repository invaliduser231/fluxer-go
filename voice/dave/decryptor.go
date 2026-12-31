package dave

import (
	"bytes"
	"sync"
	"time"
)

const (
	keyTransition = 10 * time.Second
	maxKeys       = 16
)

var opusSilence = []byte{0xf8, 0xff, 0xfe}

// Decryptor decrypts the media frames of one remote member. It is safe for concurrent
// use.
type Decryptor struct {
	mu      sync.Mutex
	keys    []*receiver
	scratch []byte
}

// NewDecryptor returns a decryptor without a key.
func NewDecryptor() *Decryptor { return &Decryptor{} }

// SetKey sets the media key of the sender. Earlier keys stay valid for 10 seconds, also
// with nil.
func (d *Decryptor) SetKey(key *KeyRatchet) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if n := len(d.keys); n > 0 && d.keys[n-1].key.equal(key) {
		return
	}
	now := time.Now()
	d.expire(now)
	for _, r := range d.keys {
		if r.expires.IsZero() {
			r.expires = now.Add(keyTransition)
		}
	}
	if key == nil {
		return
	}
	if len(d.keys) == maxKeys {
		d.keys = d.keys[1:]
	}
	d.keys = append(d.keys, newReceiver(key, now))
}

func (d *Decryptor) expire(now time.Time) {
	for len(d.keys) > 0 && !d.keys[0].expires.IsZero() && now.After(d.keys[0].expires) {
		d.keys[0] = nil
		d.keys = d.keys[1:]
	}
}

// Decrypt returns the plain frame. The Opus silence packet F8 FF FE passes unencrypted,
// because the server may send it on its own. H.264 and H.265 frames need 4-byte start
// codes. An AV1 frame may have a size in its last OBU; the result then has one too.
func (d *Decryptor) Decrypt(codec Codec, frame []byte) ([]byte, error) {
	if codec < CodecOpus || codec > CodecAV1 {
		return nil, ErrFrame
	}
	if codec == CodecOpus && bytes.Equal(frame, opusSilence) {
		return bytes.Clone(frame), nil
	}
	if codec == CodecAV1 {
		if bare, ok := withoutLastSize(frame); ok {
			if out, err := d.decrypt(bare); err == nil {
				return withLastSize(out), nil
			}
		}
	}
	return d.decrypt(frame)
}

func (d *Decryptor) decrypt(frame []byte) ([]byte, error) {
	t, ok := parseTrailer(frame)
	if !ok {
		return nil, ErrNotEncrypted
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	d.expire(now)
	if len(d.keys) == 0 {
		return nil, ErrNoKey
	}
	sealed, clear := frame[:t.body+tagSize], 0
	if len(t.ranges) > 0 {
		for _, r := range t.ranges {
			clear += r.size
		}
		d.scratch = append(gather(d.scratch[:0], frame[:t.body], t.ranges), frame[t.body:t.body+tagSize]...)
		sealed = d.scratch
	}
	result := ErrDecrypt
	for i := len(d.keys) - 1; i >= 0; i-- {
		plain, err := d.keys[i].open(now, t.nonce, sealed[clear:], sealed[:clear])
		if err == ErrReplay {
			result = err
		}
		if err != nil {
			continue
		}
		if clear == 0 {
			return plain, nil
		}
		out := bytes.Clone(frame[:t.body])
		scatter(out, plain, t.ranges)
		return out, nil
	}
	return nil, result
}

// String does not reveal the keys.
func (d *Decryptor) String() string { return "dave.Decryptor" }

// GoString does not reveal the keys.
func (d *Decryptor) GoString() string { return d.String() }
