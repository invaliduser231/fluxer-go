package mls

import (
	"bytes"
	"crypto/hpke"
	"fmt"
)

type keyPackage struct {
	raw       []byte
	unsigned  []byte
	version   uint16
	suite     uint16
	init      []byte
	leaf      *Leaf
	used      []uint16
	signature []byte
}

func (r *reader) keyPackage() *keyPackage {
	start := r.b
	k := &keyPackage{version: r.u16(), suite: r.u16(), init: r.vec(), leaf: r.leaf(), used: r.extensionTypes()}
	if r.bad {
		return k
	}
	k.unsigned = r.since(start)
	k.signature = r.vec()
	if !r.bad {
		k.raw = r.since(start)
	}
	return k
}

func (k *keyPackage) ref() []byte { return refHash("KeyPackage Reference", k.raw) }

func (k *keyPackage) verify() error {
	switch {
	case k.version != protocolMLS10 || k.suite != Suite:
		return fmt.Errorf("%w: key package suite", ErrInvalid)
	case k.leaf.source != sourceKeyPackage:
		return fmt.Errorf("%w: key package leaf source", ErrInvalid)
	case bytes.Equal(k.init, k.leaf.encryption) || !validPublicKey(k.init):
		return fmt.Errorf("%w: key package init key", ErrInvalid)
	case !k.leaf.supports(k.used):
		return fmt.Errorf("%w: key package extension", ErrInvalid)
	case !verify(k.leaf.signatureKey, "KeyPackageTBS", k.unsigned, k.signature):
		return fmt.Errorf("%w: key package signature", ErrInvalid)
	}
	return k.leaf.verify(nil, 0)
}

// OwnKeyPackage is a key package of the local member with its private keys.
type OwnKeyPackage struct {
	own  *OwnLeaf
	pkg  *keyPackage
	init hpke.PrivateKey
}

// KeyPackage returns a key package for the leaf with a fresh init key.
func (o *OwnLeaf) KeyPackage() (*OwnKeyPackage, error) {
	init, err := kem().GenerateKey()
	if err != nil {
		return nil, err
	}
	var w writer
	w.u16(protocolMLS10)
	w.u16(Suite)
	w.vec(init.PublicKey().Bytes())
	w.raw(o.leaf.raw)
	w.vec(nil)
	signature, err := o.key.sign("KeyPackageTBS", w.b)
	if err != nil {
		return nil, err
	}
	w.vec(signature)
	r := reader{b: w.b}
	k := r.keyPackage()
	return &OwnKeyPackage{o, k, init}, r.end()
}

// Bytes returns the encoded KeyPackage.
func (o *OwnKeyPackage) Bytes() []byte { return bytes.Clone(o.pkg.raw) }
