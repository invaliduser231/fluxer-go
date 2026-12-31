package mls

import (
	"bytes"
	"crypto/hpke"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
)

const (
	credentialBasic = 1

	sourceKeyPackage = 1
	sourceUpdate     = 2
	sourceCommit     = 3

	extensionRatchetTree     = 2
	extensionExternalSenders = 5
	lastDefaultExtension     = 5
)

// Leaf is an immutable LeafNode.
type Leaf struct {
	raw          []byte
	unsigned     []byte
	encryption   []byte
	signatureKey []byte
	identity     []byte
	versions     []uint16
	suites       []uint16
	extensions   []uint16
	credentials  []uint16
	source       uint8
	parentHash   []byte
	used         []uint16
	signature    []byte
}

// UserID returns the numeric user ID of the credential.
func (l *Leaf) UserID() uint64 { return binary.BigEndian.Uint64(l.identity) }

// SignatureKey returns the encoded signature public key.
func (l *Leaf) SignatureKey() []byte { return bytes.Clone(l.signatureKey) }

func (r *reader) leaf() *Leaf {
	start := r.b
	l := &Leaf{encryption: r.vec(), signatureKey: r.vec(), identity: r.credential()}
	l.versions, l.suites, l.extensions = r.u16s(), r.u16s(), r.u16s()
	r.u16s()
	l.credentials = r.u16s()
	l.source = r.u8()
	switch l.source {
	case sourceKeyPackage:
		r.take(16)
	case sourceUpdate:
	case sourceCommit:
		l.parentHash = r.vec()
	default:
		r.bad = true
	}
	l.used = r.extensionTypes()
	if len(l.identity) != 8 {
		r.bad = true
	}
	if r.bad {
		return l
	}
	l.unsigned = r.since(start)
	l.signature = r.vec()
	if !r.bad {
		l.raw = r.since(start)
	}
	return l
}

func (r *reader) credential() []byte {
	if r.u16() != credentialBasic {
		r.bad = true
	}
	return r.vec()
}

func (r *reader) extensionTypes() []uint16 {
	var types []uint16
	r.each(func(r *reader) {
		types = append(types, r.u16())
		r.vec()
	})
	return types
}

func (l *Leaf) signed(group []byte, index uint32) []byte {
	if l.source == sourceKeyPackage {
		return l.unsigned
	}
	w := writer{slices.Clone(l.unsigned)}
	w.vec(group)
	w.u32(index)
	return w.b
}

func (l *Leaf) verify(group []byte, index uint32) error {
	switch {
	case !slices.Contains(l.versions, protocolMLS10),
		!slices.Contains(l.suites, Suite),
		!slices.Contains(l.credentials, credentialBasic):
		return fmt.Errorf("%w: leaf capabilities", ErrInvalid)
	case !l.supports(l.used):
		return fmt.Errorf("%w: leaf extension", ErrInvalid)
	case !validPublicKey(l.encryption):
		return fmt.Errorf("%w: leaf encryption key", ErrInvalid)
	case !verify(l.signatureKey, "LeafNodeTBS", l.signed(group, index), l.signature):
		return fmt.Errorf("%w: leaf signature", ErrInvalid)
	}
	return nil
}

func (l *Leaf) supports(extensions []uint16) bool {
	for _, e := range extensions {
		if (e == 0 || e > lastDefaultExtension) && !slices.Contains(l.extensions, e) {
			return false
		}
	}
	return true
}

type leafParams struct {
	encryption []byte
	user       uint64
	source     uint8
	parentHash []byte
	group      []byte
	index      uint32
}

func newLeaf(p leafParams, key *SigningKey) (*Leaf, error) {
	var w writer
	w.vec(p.encryption)
	w.vec(key.public)
	w.u16(credentialBasic)
	w.vec(binary.BigEndian.AppendUint64(nil, p.user))
	w.u16s(protocolMLS10)
	w.u16s(Suite)
	w.u16s()
	w.u16s()
	w.u16s(credentialBasic)
	w.u8(p.source)
	if p.source == sourceKeyPackage {
		w.u64(0)
		w.u64(math.MaxUint64)
	} else {
		w.vec(p.parentHash)
	}
	w.vec(nil)
	unsigned := &Leaf{unsigned: w.b, source: p.source}
	signature, err := key.sign("LeafNodeTBS", unsigned.signed(p.group, p.index))
	if err != nil {
		return nil, err
	}
	w.vec(signature)
	r := reader{b: w.b}
	l := r.leaf()
	return l, r.end()
}

// OwnLeaf is the leaf of the local member with its private keys.
type OwnLeaf struct {
	leaf    *Leaf
	private hpke.PrivateKey
	key     *SigningKey
}

// NewOwnLeaf returns a leaf with a fresh encryption key.
func NewOwnLeaf(user uint64, key *SigningKey) (*OwnLeaf, error) {
	private, err := kem().GenerateKey()
	if err != nil {
		return nil, err
	}
	l, err := newLeaf(leafParams{
		encryption: private.PublicKey().Bytes(),
		user:       user,
		source:     sourceKeyPackage,
	}, key)
	if err != nil {
		return nil, err
	}
	return &OwnLeaf{l, private, key}, nil
}
