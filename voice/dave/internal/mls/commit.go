package mls

import (
	"bytes"
	"fmt"
	"slices"
)

// Pending is a commit of the local member that the server has not accepted yet.
type Pending struct {
	// Commit is the encoded MLSMessage.
	Commit []byte
	// Welcome is the encoded Welcome, or nil without new members.
	Welcome []byte
	// Group is the state after the commit.
	Group *Group
}

// Commit commits the proposals.
func (g *Group) Commit(proposals []*Proposal) (*Pending, error) {
	t, joiners, err := g.apply(proposals, g.index)
	if err != nil {
		return nil, err
	}
	if err := t.unique(); err != nil {
		return nil, err
	}
	n := g.next(t)
	c := &commit{}
	for _, p := range proposals {
		c.refs = append(c.refs, p.ref)
	}
	commitSecret := make([]byte, SecretSize)
	var steps []pathStep
	var pathSecrets [][]byte
	if pathRequired(proposals) {
		steps = t.filtered(g.index)
		if c.path, pathSecrets, err = n.updatePath(steps, joiners); err != nil {
			return nil, err
		}
		commitSecret = deriveSecret(pathSecrets[len(pathSecrets)-1], "path")
	}
	n.keep(g.private)

	content := g.commitContent(c)
	context := g.context()
	signature, err := g.key.sign("FramedContentTBS", signed(content, context))
	if err != nil {
		return nil, err
	}
	tag := n.enter(g.secrets.init, commitSecret, content, signature)

	var auth writer
	auth.vec(signature)
	auth.vec(tag)
	var w writer
	w.u16(protocolMLS10)
	w.u16(wirePublicMessage)
	w.raw(content)
	w.raw(auth.b)
	w.vec(mac(g.secrets.membership, signed(content, context), auth.b))

	pending := &Pending{Commit: w.b, Group: n}
	if len(joiners) > 0 {
		pending.Welcome, err = n.welcome(tag, proposals, joiners, steps, pathSecrets)
	}
	return pending, err
}

func (g *Group) commitContent(c *commit) []byte {
	var w writer
	w.vec(g.id)
	w.u64(g.epoch)
	w.u8(senderMember)
	w.u32(g.index)
	w.vec(nil)
	w.u8(contentCommit)
	w.commit(c)
	return w.b
}

// updatePath replaces the keys on the direct path of the local member. It returns one
// path secret per step, or a single unused one for an empty path.
func (n *Group) updatePath(steps []pathStep, joiners []uint32) (*updatePath, [][]byte, error) {
	secrets := [][]byte{random(SecretSize)}
	keys := make([][]byte, len(steps))
	for i, step := range steps {
		if i > 0 {
			secrets = append(secrets, deriveSecret(secrets[i-1], "path"))
		}
		k, err := kem().DeriveKeyPair(deriveSecret(secrets[i], "node"))
		if err != nil {
			return nil, nil, err
		}
		keys[i], n.private[step.node] = k.PublicKey().Bytes(), k
	}
	own, err := kem().GenerateKey()
	if err != nil {
		return nil, nil, err
	}
	n.private[2*n.index] = own
	parents, parentHash := n.tree.chain(steps, keys)
	leaf, err := newLeaf(leafParams{
		encryption: own.PublicKey().Bytes(),
		user:       n.tree.leaf(n.index).UserID(),
		source:     sourceCommit,
		parentHash: parentHash,
		group:      n.id,
		index:      n.index,
	}, n.key)
	if err != nil {
		return nil, nil, err
	}
	n.tree.setPath(n.index, leaf, steps, parents)

	path := &updatePath{leaf: leaf}
	context := n.context()
	for i, step := range steps {
		p := pathNode{encryption: keys[i]}
		for _, x := range recipients(step, joiners) {
			c, err := encryptWithLabel(n.tree.nodes[x].encryption(), "UpdatePathNode", context, secrets[i])
			if err != nil {
				return nil, nil, err
			}
			p.secrets = append(p.secrets, c)
		}
		path.nodes = append(path.nodes, p)
	}
	return path, secrets, nil
}

// recipients returns the nodes that a path secret is encrypted to. New members get it
// in the welcome instead.
func recipients(step pathStep, joiners []uint32) []uint32 {
	return slices.DeleteFunc(slices.Clone(step.resolution), func(x uint32) bool {
		return x%2 == 0 && slices.Contains(joiners, x/2)
	})
}

// Apply processes a commit of another member. Its proposals must equal the given set.
func (g *Group) Apply(encoded []byte, proposals []*Proposal) (*Group, error) {
	r := reader{b: encoded}
	m := r.message()
	if err := r.end(); err != nil {
		return nil, err
	}
	context := g.context()
	if err := g.checkCommit(m, context); err != nil {
		return nil, err
	}
	ordered, err := resolve(m.commit.refs, proposals)
	if err != nil {
		return nil, err
	}
	t, joiners, err := g.apply(ordered, m.sender)
	if err != nil {
		return nil, err
	}
	n := g.next(t)
	commitSecret := make([]byte, SecretSize)
	if m.commit.path != nil {
		if commitSecret, err = n.receive(g, m, joiners); err != nil {
			return nil, err
		}
	} else if pathRequired(ordered) {
		return nil, fmt.Errorf("%w: commit without path", ErrInvalid)
	}
	if err := t.unique(); err != nil {
		return nil, err
	}
	n.keep(g.private)
	if !equalTag(n.enter(g.secrets.init, commitSecret, m.content, m.signature), m.confirmation) {
		return nil, fmt.Errorf("%w: confirmation tag", ErrInvalid)
	}
	return n, nil
}

func (g *Group) checkCommit(m *message, context []byte) error {
	switch {
	case !bytes.Equal(m.group, g.id) || m.epoch != g.epoch:
		return fmt.Errorf("%w: commit for another group or epoch", ErrInvalid)
	case m.commit == nil || m.senderType != senderMember || m.sender == g.index || g.tree.leaf(m.sender) == nil:
		return fmt.Errorf("%w: commit sender", ErrInvalid)
	}
	content := signed(m.content, context)
	switch {
	case !equalTag(m.membership, mac(g.secrets.membership, content, m.auth)):
		return fmt.Errorf("%w: membership tag", ErrInvalid)
	case !verify(g.tree.leaf(m.sender).signatureKey, "FramedContentTBS", content, m.signature):
		return fmt.Errorf("%w: commit signature", ErrInvalid)
	}
	return nil
}

func resolve(refs [][]byte, proposals []*Proposal) ([]*Proposal, error) {
	byRef := make(map[string]*Proposal, len(proposals))
	for _, p := range proposals {
		byRef[string(p.ref)] = p
	}
	var out []*Proposal
	for _, ref := range refs {
		p := byRef[string(ref)]
		if p == nil {
			break
		}
		delete(byRef, string(ref))
		out = append(out, p)
	}
	if len(out) != len(refs) || len(byRef) > 0 {
		return nil, fmt.Errorf("%w: commit with another proposal set", ErrInvalid)
	}
	return out, nil
}

// receive merges the update path of a commit and returns the commit secret.
func (n *Group) receive(g *Group, m *message, joiners []uint32) ([]byte, error) {
	path := m.commit.path
	old := g.tree.leaf(m.sender)
	switch {
	case path.leaf.source != sourceCommit:
		return nil, fmt.Errorf("%w: path leaf source", ErrInvalid)
	case !bytes.Equal(path.leaf.identity, old.identity) || !bytes.Equal(path.leaf.signatureKey, old.signatureKey):
		return nil, fmt.Errorf("%w: path changes the identity", ErrInvalid)
	case bytes.Equal(path.leaf.encryption, old.encryption):
		return nil, fmt.Errorf("%w: path keeps the encryption key", ErrInvalid)
	}
	if err := path.leaf.verify(n.id, m.sender); err != nil {
		return nil, err
	}
	steps := n.tree.filtered(m.sender)
	if len(steps) != len(path.nodes) {
		return nil, fmt.Errorf("%w: path length", ErrInvalid)
	}
	keys := make([][]byte, len(steps))
	for i, p := range path.nodes {
		if !validPublicKey(p.encryption) || len(p.secrets) != len(recipients(steps[i], joiners)) {
			return nil, fmt.Errorf("%w: path node", ErrInvalid)
		}
		keys[i] = p.encryption
	}
	parents, parentHash := n.tree.chain(steps, keys)
	if !bytes.Equal(parentHash, path.leaf.parentHash) {
		return nil, fmt.Errorf("%w: parent hash", ErrInvalid)
	}
	n.tree.setPath(m.sender, path.leaf, steps, parents)

	for i, step := range steps {
		if !below(2*n.index, step.node) {
			continue
		}
		for j, x := range recipients(step, joiners) {
			k := g.private[x]
			if k == nil || !bytes.Equal(k.PublicKey().Bytes(), n.tree.nodes[x].encryption()) {
				continue
			}
			secret, err := decryptWithLabel(k, "UpdatePathNode", n.context(), path.nodes[i].secrets[j])
			if err != nil {
				return nil, err
			}
			return n.install(step.node, secret)
		}
		break
	}
	return nil, fmt.Errorf("%w: no path secret for this member", ErrInvalid)
}
