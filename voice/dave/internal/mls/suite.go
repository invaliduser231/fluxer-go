package mls

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/hpke"
	"crypto/rand"
	"crypto/sha512"
	"encoding/binary"
	"fmt"
)

const (
	// Suite is FLUXER_MLKEM768P256_AES256GCM_SHA384_MLDSA65P256.
	Suite = 0xF100
	// SecretSize is the output size of the KDF of the suite.
	SecretSize = 48
	// KeySize is the AEAD key size of the suite.
	KeySize = 32

	protocolMLS10 = 1
	nonceSize     = 12
	labelPrefix   = "MLS 1.0 "
)

func kem() hpke.KEM { return hpke.MLKEM768P256() }

func random(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

func hash(parts ...[]byte) []byte {
	h := sha512.New384()
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

func mac(key []byte, parts ...[]byte) []byte {
	h := hmac.New(sha512.New384, key)
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

func extract(salt, secret []byte) []byte {
	out, err := hkdf.Extract(sha512.New384, secret, salt)
	if err != nil {
		panic(err)
	}
	return out
}

func expandWithLabel(secret []byte, label string, context []byte, n int) []byte {
	var w writer
	w.u16(uint16(n))
	w.vec([]byte(labelPrefix + label))
	w.vec(context)
	out, err := hkdf.Expand(sha512.New384, secret, string(w.b), n)
	if err != nil {
		panic(err)
	}
	return out
}

func deriveSecret(secret []byte, label string) []byte {
	return expandWithLabel(secret, label, nil, SecretSize)
}

// DeriveTreeSecret derives a value of a generation from a ratchet secret.
func DeriveTreeSecret(secret []byte, label string, generation uint32, n int) []byte {
	return expandWithLabel(secret, label, binary.BigEndian.AppendUint32(nil, generation), n)
}

func refHash(label string, value []byte) []byte {
	var w writer
	w.vec([]byte(labelPrefix + label))
	w.vec(value)
	return hash(w.b)
}

func labeled(label string, content []byte) []byte {
	var w writer
	w.vec([]byte(labelPrefix + label))
	w.vec(content)
	return w.b
}

type ciphertext struct{ kem, data []byte }

func (r *reader) ciphertext() ciphertext { return ciphertext{r.vec(), r.vec()} }

func (w *writer) ciphertext(c ciphertext) {
	w.vec(c.kem)
	w.vec(c.data)
}

func encryptWithLabel(public []byte, label string, context, plaintext []byte) (ciphertext, error) {
	key, err := kem().NewPublicKey(public)
	if err != nil {
		return ciphertext{}, fmt.Errorf("%w: encryption key", ErrInvalid)
	}
	enc, s, err := hpke.NewSender(key, hpke.HKDFSHA384(), hpke.AES256GCM(), labeled(label, context))
	if err != nil {
		return ciphertext{}, fmt.Errorf("dave: encrypt %s: %w", label, err)
	}
	data, err := s.Seal(nil, plaintext)
	if err != nil {
		return ciphertext{}, fmt.Errorf("dave: encrypt %s: %w", label, err)
	}
	return ciphertext{enc, data}, nil
}

func decryptWithLabel(key hpke.PrivateKey, label string, context []byte, c ciphertext) ([]byte, error) {
	r, err := hpke.NewRecipient(c.kem, key, hpke.HKDFSHA384(), hpke.AES256GCM(), labeled(label, context))
	if err != nil {
		return nil, fmt.Errorf("%w: %s does not decrypt", ErrInvalid, label)
	}
	plaintext, err := r.Open(nil, c.data)
	if err != nil {
		return nil, fmt.Errorf("%w: %s does not decrypt", ErrInvalid, label)
	}
	return plaintext, nil
}

func validPublicKey(b []byte) bool {
	_, err := kem().NewPublicKey(b)
	return err == nil
}

// NewGCM returns AES-256-GCM for a 32-byte key.
func NewGCM(key []byte) cipher.AEAD {
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		panic(err)
	}
	return gcm
}
