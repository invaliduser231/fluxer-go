package dave

import (
	"crypto/cipher"
	"encoding/binary"
	"sync"
)

const maxAttempts = 10

// Encryptor encrypts the media frames of the local member. It is safe for concurrent
// use.
type Encryptor struct {
	mu         sync.Mutex
	key        *KeyRatchet
	aead       cipher.AEAD
	generation uint32
	scratch    []byte
}

// NewEncryptor returns an encryptor without a key.
func NewEncryptor() *Encryptor { return &Encryptor{} }

// SetKey sets the media key. With nil, Encrypt returns ErrNoKey.
func (e *Encryptor) SetKey(key *KeyRatchet) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.key.equal(key) {
		return
	}
	e.key, e.aead, e.generation = key, nil, 0
}

// Encrypt returns the encrypted frame with its trailer. The frame is an Opus packet or a
// video access unit, with Annex B start codes for H.264 and H.265 and as OBUs for AV1. It
// is not changed.
func (e *Encryptor) Encrypt(codec Codec, frame []byte) ([]byte, error) {
	limit := maxVideoFrame
	if codec == CodecOpus {
		limit = maxAudioFrame
	}
	if codec < CodecOpus || codec > CodecAV1 || len(frame) == 0 || len(frame) > limit {
		return nil, ErrFrame
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.key == nil {
		return nil, ErrNoKey
	}
	s := splitFrame(codec, frame)
	ranges := appendRanges(nil, s.ranges)
	if len(s.frame) == 0 || len(ranges) > maxRangeBytes {
		return nil, ErrFrame
	}
	for range maxAttempts {
		out, err := e.seal(s, ranges)
		if err != nil {
			return nil, err
		}
		if codec != CodecH264 && codec != CodecH265 || !startsUnit(out, s.ranges) {
			return out, nil
		}
	}
	return nil, ErrFrame
}

func (e *Encryptor) seal(s split, ranges []byte) ([]byte, error) {
	count := e.key.sent.Add(1) - 1
	generation := uint32(count >> generationShift)
	if count >= maxSendGenerations<<generationShift {
		return nil, ErrKeyUsedUp
	}
	if e.aead == nil || generation != e.generation {
		e.aead, e.generation = e.key.aead(generation), generation
	}
	var nonce [nonceSize]byte
	putNonce(&nonce, uint32(count))

	out := make([]byte, 0, len(s.frame)+trailerSize+maxTrailerData)
	if len(s.ranges) == 0 {
		out = e.aead.Seal(out, nonce[:], s.frame, nil)
	} else {
		e.scratch = gather(e.scratch[:0], s.frame, s.ranges)
		n := 0
		for _, r := range s.ranges {
			n += r.size
		}
		sealed := e.aead.Seal(e.scratch[n:n], nonce[:], e.scratch[n:], e.scratch[:n])
		out = append(out, s.frame...)
		scatter(out, sealed[:len(sealed)-tagSize], s.ranges)
		out = append(out, sealed[len(sealed)-tagSize:]...)
	}
	out = binary.AppendUvarint(out, uint64(uint32(count)))
	out = append(out, ranges...)
	size := len(out) - len(s.frame) + 3
	return append(out, byte(size), marker, marker), nil
}

// String does not reveal the key.
func (e *Encryptor) String() string { return "dave.Encryptor" }

// GoString does not reveal the key.
func (e *Encryptor) GoString() string { return e.String() }
