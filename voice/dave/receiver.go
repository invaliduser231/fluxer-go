package dave

import (
	"crypto/cipher"
	"slices"
	"time"
)

const (
	generationExpiry  = 10 * time.Second
	maxGenerationGap  = 250
	maxMissingNonces  = 1000
	maxFramesPerSec   = 50 + 2*60
	generationWrap    = 1 << 8
	generationCounter = 1<<generationShift - 1
)

// receiver holds one key of a sender and the nonces seen under it.
type receiver struct {
	key     *KeyRatchet
	created time.Time
	expires time.Time

	generations map[uint32]*generationKey
	oldest      uint32
	newest      uint32

	seen    bool
	highest uint64
	// missing holds skipped nonces in ascending order. They may still arrive.
	missing []uint64
}

type generationKey struct {
	aead    cipher.AEAD
	expires time.Time
}

func newReceiver(key *KeyRatchet, now time.Time) *receiver {
	return &receiver{key: key, created: now, generations: map[uint32]*generationKey{}}
}

func (r *receiver) open(now time.Time, truncated uint32, sealed, clear []byte) ([]byte, error) {
	generation := r.unwrap(truncated >> generationShift)
	counter := uint64(generation)<<generationShift | uint64(truncated&generationCounter)
	if r.seen && counter <= r.highest {
		if _, ok := slices.BinarySearch(r.missing, counter); !ok {
			return nil, ErrReplay
		}
	}
	k := r.generation(now, generation)
	if k == nil {
		return nil, ErrDecrypt
	}
	var nonce [nonceSize]byte
	putNonce(&nonce, truncated)
	plain, err := k.aead.Open(nil, nonce[:], sealed, clear)
	if err != nil {
		return nil, ErrDecrypt
	}
	r.accept(now, generation, counter)
	return plain, nil
}

// unwrap extends the generation byte of a nonce to the first generation from the oldest
// known one onwards.
func (r *receiver) unwrap(b uint32) uint32 {
	base := r.oldest / generationWrap
	if b < r.oldest%generationWrap {
		base++
	}
	return base*generationWrap + b
}

func (r *receiver) generation(now time.Time, g uint32) *generationKey {
	for i, k := range r.generations {
		if !k.expires.IsZero() && now.After(k.expires) {
			delete(r.generations, i)
		}
	}
	for r.oldest < r.newest && r.generations[r.oldest] == nil {
		r.oldest++
	}
	frames := int64(now.Sub(r.created)/time.Second) * maxFramesPerSec
	if g < r.oldest || g > r.newest+maxGenerationGap || int64(g) > frames>>generationShift {
		return nil
	}
	k := r.generations[g]
	if k == nil {
		k = &generationKey{aead: r.key.aead(g)}
		if g < r.newest {
			k.expires = now.Add(generationExpiry)
		}
		r.generations[g] = k
	}
	return k
}

func (r *receiver) accept(now time.Time, generation uint32, counter uint64) {
	switch {
	case !r.seen:
		r.seen, r.highest = true, counter
	case counter > r.highest:
		skipped := min(counter-r.highest-1, maxMissingNonces)
		if drop := len(r.missing) + int(skipped) - maxMissingNonces; drop > 0 {
			r.missing = slices.Delete(r.missing, 0, drop)
		}
		for n := counter - skipped; n < counter; n++ {
			r.missing = append(r.missing, n)
		}
		r.highest = counter
	default:
		if i, ok := slices.BinarySearch(r.missing, counter); ok {
			r.missing = slices.Delete(r.missing, i, i+1)
		}
	}
	if generation <= r.newest {
		return
	}
	r.newest = generation
	for g, k := range r.generations {
		if g < generation && k.expires.IsZero() {
			k.expires = now.Add(generationExpiry)
		}
	}
}
