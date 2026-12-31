package mls

import (
	"bytes"
	"crypto/hpke"
	"fmt"
)

func (n *Group) welcome(tag []byte, proposals []*Proposal, joiners []uint32, steps []pathStep, secrets [][]byte) ([]byte, error) {
	info, err := n.groupInfo(tag)
	if err != nil {
		return nil, err
	}
	sealed := NewGCM(welcomeKey(n.secrets.welcome)).Seal(nil, welcomeNonce(n.secrets.welcome), info, nil)

	var w writer
	w.u16(Suite)
	var members writer
	for _, p := range proposals {
		if p.add == nil {
			continue
		}
		index := joiners[0]
		joiners = joiners[1:]
		var s writer
		s.vec(n.secrets.joiner)
		shared := sharedSecret(index, steps, secrets)
		s.flag(shared != nil)
		if shared != nil {
			s.vec(shared)
		}
		s.vec(nil)
		c, err := encryptWithLabel(p.add.init, "Welcome", sealed, s.b)
		if err != nil {
			return nil, err
		}
		members.vec(p.add.ref())
		members.ciphertext(c)
	}
	w.vec(members.b)
	w.vec(sealed)
	return w.b, nil
}

func sharedSecret(joiner uint32, steps []pathStep, secrets [][]byte) []byte {
	for i, step := range steps {
		if below(2*joiner, step.node) {
			return secrets[i]
		}
	}
	return nil
}

func welcomeKey(secret []byte) []byte { return expandWithLabel(secret, "key", nil, KeySize) }

func welcomeNonce(secret []byte) []byte { return expandWithLabel(secret, "nonce", nil, nonceSize) }

func (n *Group) groupInfo(tag []byte) ([]byte, error) {
	var w writer
	w.raw(n.context())
	w.nested(func(w *writer) {
		w.u16(extensionRatchetTree)
		w.nested(func(w *writer) { w.tree(n.tree) })
	})
	w.vec(tag)
	w.u32(n.index)
	signature, err := n.key.sign("GroupInfoTBS", w.b)
	if err != nil {
		return nil, err
	}
	w.vec(signature)
	return w.b, nil
}

type groupInfo struct {
	unsigned  []byte
	epoch     uint64
	treeHash  []byte
	confirmed []byte
	tree      *tree
	tag       []byte
	signer    uint32
	signature []byte
}

// Join enters a group with a welcome for the key package.
func Join(welcome []byte, pkg *OwnKeyPackage, id []byte, sender *Sender) (*Group, error) {
	joiner, shared, sealed, err := openSecrets(welcome, pkg)
	if err != nil {
		return nil, err
	}
	_, secret := welcomeSecret(joiner)
	plain, err := NewGCM(welcomeKey(secret)).Open(nil, welcomeNonce(secret), sealed, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: group info does not decrypt", ErrInvalid)
	}
	info, err := parseGroupInfo(plain, id, sender)
	if err != nil {
		return nil, err
	}
	if err := info.verify(id); err != nil {
		return nil, err
	}
	g := &Group{
		id:        id,
		epoch:     info.epoch,
		sender:    sender,
		tree:      info.tree,
		key:       pkg.own.key,
		private:   map[uint32]hpke.PrivateKey{},
		confirmed: info.confirmed,
		interim:   interimHash(info.confirmed, info.tag),
	}
	found := false
	info.tree.each(func(i uint32, l *Leaf) error {
		if bytes.Equal(l.raw, pkg.own.leaf.raw) {
			g.index, found = i, true
		}
		return nil
	})
	if !found {
		return nil, fmt.Errorf("%w: welcome without own leaf", ErrInvalid)
	}
	g.private[2*g.index] = pkg.own.private
	if shared != nil {
		x := 2 * g.index
		for !below(2*info.signer, x) {
			x = parent(x)
		}
		if _, err := g.install(x, shared); err != nil {
			return nil, err
		}
	}
	g.secrets = newEpoch(joiner, g.context())
	if !equalTag(mac(g.secrets.confirmation, g.confirmed), info.tag) {
		return nil, fmt.Errorf("%w: confirmation tag", ErrInvalid)
	}
	return g, nil
}

func openSecrets(welcome []byte, pkg *OwnKeyPackage) (joiner, shared, sealed []byte, err error) {
	r := reader{b: welcome}
	suite := r.u16()
	ref := pkg.pkg.ref()
	var own *ciphertext
	r.each(func(r *reader) {
		member, c := r.vec(), r.ciphertext()
		if bytes.Equal(member, ref) {
			own = &c
		}
	})
	sealed = r.vec()
	if err := r.end(); err != nil {
		return nil, nil, nil, err
	}
	if suite != Suite || own == nil {
		return nil, nil, nil, fmt.Errorf("%w: welcome for another key package", ErrInvalid)
	}
	plain, err := decryptWithLabel(pkg.init, "Welcome", sealed, *own)
	if err != nil {
		return nil, nil, nil, err
	}
	r = reader{b: plain}
	joiner = r.vec()
	if r.flag() {
		shared = r.vec()
	}
	psks := r.vec()
	if err := r.end(); err != nil {
		return nil, nil, nil, err
	}
	if len(joiner) != SecretSize || shared != nil && len(shared) != SecretSize || len(psks) > 0 {
		return nil, nil, nil, fmt.Errorf("%w: group secrets", ErrInvalid)
	}
	return joiner, shared, sealed, nil
}

func parseGroupInfo(plain, id []byte, sender *Sender) (*groupInfo, error) {
	r := reader{b: plain}
	info := &groupInfo{}
	version, suite, group := r.u16(), r.u16(), r.vec()
	info.epoch, info.treeHash, info.confirmed = r.u64(), r.vec(), r.vec()
	start := r.b
	r.extensionTypes()
	if r.bad {
		return nil, ErrMalformed
	}
	extensions := r.since(start)
	r.each(func(r *reader) {
		kind, data := r.u16(), reader{b: r.vec()}
		if kind != extensionRatchetTree {
			return
		}
		info.tree = data.tree()
		r.bad = r.bad || data.end() != nil
	})
	info.tag, info.signer = r.vec(), r.u32()
	if r.bad {
		return nil, ErrMalformed
	}
	info.unsigned = r.since(plain)
	info.signature = r.vec()
	if err := r.end(); err != nil {
		return nil, err
	}
	switch {
	case version != protocolMLS10 || suite != Suite || !bytes.Equal(group, id):
		return nil, fmt.Errorf("%w: welcome to another group", ErrInvalid)
	case !bytes.Equal(extensions, sender.extensions):
		return nil, fmt.Errorf("%w: welcome with another external sender", ErrInvalid)
	case info.tree == nil:
		return nil, fmt.Errorf("%w: welcome without ratchet tree", ErrInvalid)
	}
	return info, nil
}

func (info *groupInfo) verify(id []byte) error {
	t := info.tree
	if !bytes.Equal(t.hash(t.root()), info.treeHash) {
		return fmt.Errorf("%w: tree hash", ErrInvalid)
	}
	signer := t.leaf(info.signer)
	if signer == nil || !verify(signer.signatureKey, "GroupInfoTBS", info.unsigned, info.signature) {
		return fmt.Errorf("%w: group info signature", ErrInvalid)
	}
	return t.validate(id)
}
