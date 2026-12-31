package mls

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/asn1"
	"errors"
	"math/big"
)

const (
	signatureLabel  = "COMPSIG-MLDSA65-ECDSA-P256-SHA512"
	signaturePrefix = "CompositeAlgorithmSignatures2025" + signatureLabel + "\x00"

	signingKeySize = 83
	scalarOffset   = 39
	pointSize      = 65
)

// The ECPrivateKey structure around the scalar, without the public key.
var (
	scalarPrefix = []byte{0x30, 0x31, 0x02, 0x01, 0x01, 0x04, 0x20}
	scalarSuffix = []byte{0xa0, 0x0a, 0x06, 0x08, 0x2a, 0x86, 0x48, 0xce, 0x3d, 0x03, 0x01, 0x07}

	halfOrder = new(big.Int).Rsh(elliptic.P256().Params().N, 1)
)

// SigningKey is a private key of id-MLDSA65-ECDSA-P256-SHA512 (RFC 10073).
type SigningKey struct {
	mldsa  *mldsa.PrivateKey
	ecdsa  *ecdsa.PrivateKey
	public []byte
}

// NewSigningKey generates a key.
func NewSigningKey() (*SigningKey, error) {
	m, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		return nil, err
	}
	e, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	return newSigningKey(m, e)
}

// ParseSigningKey reads the encoding written by Bytes.
func ParseSigningKey(b []byte) (*SigningKey, error) {
	invalid := errors.New("dave: invalid signing key")
	if len(b) != signingKeySize ||
		!bytes.Equal(b[mldsa.PrivateKeySize:scalarOffset], scalarPrefix) ||
		!bytes.Equal(b[signingKeySize-len(scalarSuffix):], scalarSuffix) {
		return nil, invalid
	}
	m, err := mldsa.NewPrivateKey(mldsa.MLDSA65(), b[:mldsa.PrivateKeySize])
	if err != nil {
		return nil, invalid
	}
	e, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), b[scalarOffset:signingKeySize-len(scalarSuffix)])
	if err != nil {
		return nil, invalid
	}
	return newSigningKey(m, e)
}

func newSigningKey(m *mldsa.PrivateKey, e *ecdsa.PrivateKey) (*SigningKey, error) {
	point, err := e.PublicKey.Bytes()
	if err != nil {
		return nil, err
	}
	return &SigningKey{m, e, append(m.PublicKey().Bytes(), point...)}, nil
}

// Bytes returns the 83-byte RFC 10073 encoding: the ML-DSA seed and an ECPrivateKey.
func (k *SigningKey) Bytes() []byte {
	scalar, err := k.ecdsa.Bytes()
	if err != nil {
		panic(err)
	}
	return bytes.Join([][]byte{k.mldsa.Bytes(), scalarPrefix, scalar, scalarSuffix}, nil)
}

// Public returns the encoded public key.
func (k *SigningKey) Public() []byte { return bytes.Clone(k.public) }

func (k *SigningKey) sign(label string, content []byte) ([]byte, error) {
	message := representative(labeled(label, content))
	m, err := k.mldsa.Sign(rand.Reader, message, &mldsa.Options{Context: signatureLabel})
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(message)
	r, s, err := ecdsa.Sign(rand.Reader, k.ecdsa, digest[:])
	if err != nil {
		return nil, err
	}
	if s.Cmp(halfOrder) > 0 {
		s.Sub(elliptic.P256().Params().N, s)
	}
	e, err := asn1.Marshal(ecdsaSignature{r, s})
	if err != nil {
		return nil, err
	}
	return append(m, e...), nil
}

type ecdsaSignature struct{ R, S *big.Int }

func parsePublic(b []byte) (*mldsa.PublicKey, *ecdsa.PublicKey, bool) {
	if len(b) != mldsa.MLDSA65PublicKeySize+pointSize {
		return nil, nil, false
	}
	m, err := mldsa.NewPublicKey(mldsa.MLDSA65(), b[:mldsa.MLDSA65PublicKeySize])
	if err != nil {
		return nil, nil, false
	}
	e, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), b[mldsa.MLDSA65PublicKeySize:])
	return m, e, err == nil
}

func validSignatureKey(b []byte) bool {
	_, _, ok := parsePublic(b)
	return ok
}

func verify(public []byte, label string, content, signature []byte) bool {
	m, e, ok := parsePublic(public)
	if !ok || len(signature) <= mldsa.MLDSA65SignatureSize {
		return false
	}
	ecdsaPart := signature[mldsa.MLDSA65SignatureSize:]
	var parsed ecdsaSignature
	if rest, err := asn1.Unmarshal(ecdsaPart, &parsed); err != nil || len(rest) > 0 || parsed.S.Cmp(halfOrder) > 0 {
		return false
	}
	message := representative(labeled(label, content))
	digest := sha256.Sum256(message)
	return ecdsa.VerifyASN1(e, digest[:], ecdsaPart) &&
		mldsa.Verify(m, message, signature[:mldsa.MLDSA65SignatureSize], &mldsa.Options{Context: signatureLabel}) == nil
}

func representative(message []byte) []byte {
	digest := sha512.Sum512(message)
	return append([]byte(signaturePrefix), digest[:]...)
}
