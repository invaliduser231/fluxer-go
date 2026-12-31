package mls

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// ExternalSender signs proposals for a group. Only servers and tests need it.
type ExternalSender struct{ key *SigningKey }

// NewExternalSender returns a sender with a fresh key.
func NewExternalSender() (*ExternalSender, error) {
	key, err := NewSigningKey()
	if err != nil {
		return nil, err
	}
	return &ExternalSender{key}, nil
}

// Package returns the encoded ExternalSender.
func (e *ExternalSender) Package() []byte {
	var w writer
	w.vec(e.key.public)
	w.u16(credentialBasic)
	w.vec(make([]byte, 8))
	return w.b
}

// Add returns a message that proposes to add a key package.
func (e *ExternalSender) Add(group []byte, epoch uint64, keyPackage []byte) ([]byte, error) {
	r := reader{b: keyPackage}
	k := r.keyPackage()
	if err := r.end(); err != nil {
		return nil, err
	}
	if err := k.verify(); err != nil {
		return nil, err
	}
	return e.propose(group, epoch, binary.BigEndian.AppendUint16(nil, proposalAdd), keyPackage)
}

// Remove returns a message that proposes to remove a leaf.
func (e *ExternalSender) Remove(group []byte, epoch uint64, leaf uint32) ([]byte, error) {
	return e.propose(group, epoch, binary.BigEndian.AppendUint16(nil, proposalRemove), binary.BigEndian.AppendUint32(nil, leaf))
}

func (e *ExternalSender) propose(group []byte, epoch uint64, proposal ...[]byte) ([]byte, error) {
	var content writer
	content.vec(group)
	content.u64(epoch)
	content.u8(senderExternal)
	content.u32(0)
	content.vec(nil)
	content.u8(contentProposal)
	content.raw(bytes.Join(proposal, nil))
	signature, err := e.key.sign("FramedContentTBS", signed(content.b, nil))
	if err != nil {
		return nil, err
	}
	w := writer{signed(content.b, nil)}
	w.vec(signature)
	return w.b, nil
}

// EncodeProposals returns an op 27 payload with messages.
func EncodeProposals(messages ...[]byte) []byte {
	var w writer
	w.flag(false)
	w.vec(bytes.Join(messages, nil))
	return w.b
}

// EncodeRevoke returns an op 27 payload that revokes proposals.
func EncodeRevoke(refs ...[]byte) []byte {
	var w writer
	w.flag(true)
	w.nested(func(w *writer) {
		for _, ref := range refs {
			w.vec(ref)
		}
	})
	return w.b
}

// MessageRef returns the proposal reference of a message.
func MessageRef(message []byte) ([]byte, error) {
	r := reader{b: message}
	m := r.message()
	return m.ref(), r.end()
}

// SplitCommit splits an op 28 payload. welcome is nil when there is none.
func SplitCommit(payload []byte) (commit, welcome []byte, err error) {
	r := reader{b: payload}
	if r.message(); r.bad {
		return nil, nil, ErrMalformed
	}
	commit = r.since(payload)
	if len(r.b) > 0 {
		welcome = r.b
	}
	return commit, welcome, nil
}

// WelcomeFor returns the part of a welcome that a key package needs.
func WelcomeFor(welcome, keyPackage []byte) ([]byte, error) {
	r := reader{b: keyPackage}
	k := r.keyPackage()
	if err := r.end(); err != nil {
		return nil, err
	}
	var w writer
	r = reader{b: welcome}
	w.u16(r.u16())
	found := false
	w.nested(func(w *writer) {
		r.each(func(r *reader) {
			start := r.b
			ref := r.vec()
			r.ciphertext()
			if !r.bad && bytes.Equal(ref, k.ref()) {
				w.raw(r.since(start))
				found = true
			}
		})
	})
	w.vec(r.vec())
	if err := r.end(); err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("%w: no welcome for the key package", ErrInvalid)
	}
	return w.b, nil
}

// Private returns the private init key and leaf key of a key package.
func (o *OwnKeyPackage) Private() (init, leaf []byte, err error) {
	if init, err = o.init.Bytes(); err != nil {
		return nil, nil, err
	}
	leaf, err = o.own.private.Bytes()
	return init, leaf, err
}

// LoadKeyPackage restores a key package from its encoding and private keys.
func LoadKeyPackage(keyPackage, init, leaf []byte, key *SigningKey) (*OwnKeyPackage, error) {
	r := reader{b: keyPackage}
	k := r.keyPackage()
	if err := r.end(); err != nil {
		return nil, err
	}
	initKey, err := kem().NewPrivateKey(init)
	if err != nil {
		return nil, err
	}
	leafKey, err := kem().NewPrivateKey(leaf)
	if err != nil {
		return nil, err
	}
	return &OwnKeyPackage{&OwnLeaf{k.leaf, leafKey, key}, k, initKey}, nil
}
