package mls

import (
	"bytes"
	"crypto/hmac"
	"crypto/hpke"
	"fmt"
	"slices"
)

// Group is the state of the local member in one epoch. It does not change; commits
// return a new Group.
type Group struct {
	id        []byte
	epoch     uint64
	sender    *Sender
	tree      *tree
	index     uint32
	key       *SigningKey
	private   map[uint32]hpke.PrivateKey
	confirmed []byte
	interim   []byte
	secrets   epochSecrets
}

// NewGroup creates a group that only holds the local member.
func NewGroup(id []byte, own *OwnLeaf, sender *Sender) *Group {
	g := &Group{
		id:      id,
		sender:  sender,
		tree:    &tree{nodes: []node{{leaf: own.leaf}}},
		key:     own.key,
		private: map[uint32]hpke.PrivateKey{0: own.private},
	}
	g.secrets = newEpoch(random(SecretSize), g.context())
	g.interim = interimHash(nil, mac(g.secrets.confirmation, nil))
	return g
}

// Epoch returns the epoch number.
func (g *Group) Epoch() uint64 { return g.epoch }

// Members returns the leaves of all members.
func (g *Group) Members() []*Leaf {
	var out []*Leaf
	g.tree.each(func(_ uint32, l *Leaf) error {
		out = append(out, l)
		return nil
	})
	return out
}

// Authenticator returns the epoch authenticator.
func (g *Group) Authenticator() []byte { return g.secrets.authenticator }

// Export derives an exporter secret.
func (g *Group) Export(label string, context []byte, n int) []byte {
	return expandWithLabel(deriveSecret(g.secrets.exporter, label), "exported", hash(context), n)
}

func (g *Group) context() []byte {
	var w writer
	w.u16(protocolMLS10)
	w.u16(Suite)
	w.vec(g.id)
	w.u64(g.epoch)
	w.vec(g.tree.hash(g.tree.root()))
	w.vec(g.confirmed)
	w.raw(g.sender.extensions)
	return w.b
}

func interimHash(confirmed, tag []byte) []byte {
	var w writer
	w.vec(tag)
	return hash(confirmed, w.b)
}

// Proposals checks the messages of an update and returns their proposals.
func (g *Group) Proposals(u *Update) ([]*Proposal, error) {
	out := make([]*Proposal, 0, len(u.messages))
	for _, m := range u.messages {
		switch {
		case !bytes.Equal(m.group, g.id) || m.epoch != g.epoch:
			return nil, fmt.Errorf("%w: proposal for another group or epoch", ErrInvalid)
		case m.senderType != senderExternal || m.sender != 0 || m.proposal == nil:
			return nil, fmt.Errorf("%w: proposal sender", ErrInvalid)
		case !verify(g.sender.signatureKey, "FramedContentTBS", signed(m.content, nil), m.signature):
			return nil, fmt.Errorf("%w: proposal signature", ErrInvalid)
		}
		if m.proposal.add != nil {
			if err := m.proposal.add.verify(); err != nil {
				return nil, err
			}
		}
		m.proposal.ref = m.ref()
		out = append(out, m.proposal)
	}
	return out, nil
}

// apply returns the tree after the proposals and the indexes of the new leaves.
func (g *Group) apply(proposals []*Proposal, committer uint32) (*tree, []uint32, error) {
	t := g.tree.clone()
	for _, p := range proposals {
		switch {
		case p.add != nil:
			continue
		case p.remove == g.index && t.leaf(g.index) != nil:
			return nil, nil, ErrRemoved
		case p.remove == committer || t.leaf(p.remove) == nil:
			return nil, nil, fmt.Errorf("%w: removed leaf %d", ErrInvalid, p.remove)
		}
		t.blank(p.remove)
	}
	var joiners []uint32
	for _, p := range proposals {
		if p.add != nil {
			joiners = append(joiners, t.add(p.add.leaf))
		}
	}
	t.truncate()
	return t, joiners, nil
}

func pathRequired(proposals []*Proposal) bool {
	return len(proposals) == 0 || slices.ContainsFunc(proposals, func(p *Proposal) bool { return p.add == nil })
}

// next returns the state of the following epoch without its secrets.
func (g *Group) next(t *tree) *Group {
	n := *g
	n.epoch++
	n.tree = t
	n.private = map[uint32]hpke.PrivateKey{}
	return &n
}

// keep takes over the private keys that still match the tree.
func (g *Group) keep(old map[uint32]hpke.PrivateKey) {
	for x, k := range old {
		if int(x) < len(g.tree.nodes) && !g.tree.nodes[x].blank() &&
			bytes.Equal(g.tree.nodes[x].encryption(), k.PublicKey().Bytes()) {
			g.private[x] = k
		}
	}
}

// install derives the keys from the path secret of node x upwards and returns the commit
// secret.
func (g *Group) install(x uint32, secret []byte) ([]byte, error) {
	for ; ; x = parent(x) {
		if n := &g.tree.nodes[x]; n.parent != nil {
			k, err := kem().DeriveKeyPair(deriveSecret(secret, "node"))
			if err != nil {
				return nil, err
			}
			if !bytes.Equal(k.PublicKey().Bytes(), n.parent.encryption) {
				return nil, fmt.Errorf("%w: path secret", ErrInvalid)
			}
			g.private[x] = k
			secret = deriveSecret(secret, "path")
		}
		if x == g.tree.root() {
			return secret, nil
		}
	}
}

// enter computes the secrets of the epoch from a commit message.
func (g *Group) enter(init, commitSecret, content, signature []byte) (tag []byte) {
	var w writer
	w.u16(wirePublicMessage)
	w.raw(content)
	w.vec(signature)
	g.confirmed = hash(g.interim, w.b)
	context := g.context()
	g.secrets = newEpoch(joinerSecret(init, commitSecret, context), context)
	tag = mac(g.secrets.confirmation, g.confirmed)
	g.interim = interimHash(g.confirmed, tag)
	return tag
}

func equalTag(a, b []byte) bool { return hmac.Equal(a, b) }
