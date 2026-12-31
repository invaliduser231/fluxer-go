package dave

import (
	"bytes"
	"crypto/cipher"
	"sync/atomic"

	"github.com/invaliduser231/fluxer-go/voice/dave/internal/mls"
)

// SigningKey is the identity key of a member. Keep it to have the same verification
// codes in every call.
type SigningKey struct{ key *mls.SigningKey }

// NewSigningKey generates a signing key.
func NewSigningKey() (*SigningKey, error) {
	k, err := mls.NewSigningKey()
	if err != nil {
		return nil, err
	}
	return &SigningKey{k}, nil
}

// ParseSigningKey reads a key written by SigningKey.Bytes.
func ParseSigningKey(b []byte) (*SigningKey, error) {
	k, err := mls.ParseSigningKey(b)
	if err != nil {
		return nil, err
	}
	return &SigningKey{k}, nil
}

// Bytes returns the private key for storage, in the 83-byte encoding of RFC 10073.
func (k *SigningKey) Bytes() []byte { return k.key.Bytes() }

// PublicKey returns the encoded public key.
func (k *SigningKey) PublicKey() []byte { return k.key.Public() }

// String does not reveal the key.
func (k *SigningKey) String() string { return "dave.SigningKey" }

// GoString does not reveal the key.
func (k *SigningKey) GoString() string { return k.String() }

const (
	generationShift = 24
	// Encryptors stop here instead of wrapping, like the Fluxer apps.
	maxSendGenerations = 16
)

// KeyRatchet holds the media keys of one sender in one epoch. It also counts the nonces
// used for sending, so encryptors that share a KeyRatchet never repeat one.
type KeyRatchet struct {
	secret []byte
	sent   atomic.Uint64
}

func (r *KeyRatchet) equal(other *KeyRatchet) bool {
	return r != nil && other != nil && bytes.Equal(r.secret, other.secret)
}

func (r *KeyRatchet) aead(generation uint32) cipher.AEAD {
	secret := r.secret
	for i := range generation {
		secret = mls.DeriveTreeSecret(secret, "secret", i, mls.SecretSize)
	}
	return mls.NewGCM(mls.DeriveTreeSecret(secret, "key", generation, mls.KeySize))
}

// String does not reveal the key.
func (r *KeyRatchet) String() string { return "dave.KeyRatchet" }

// GoString does not reveal the key.
func (r *KeyRatchet) GoString() string { return r.String() }
