package mls

import "fmt"

const (
	wirePublicMessage = 1

	senderMember   = 1
	senderExternal = 2

	contentProposal = 2
	contentCommit   = 3

	proposalAdd    = 1
	proposalRemove = 3

	referenceProposal = 2
)

// message is a parsed PublicMessage. content and auth are the encodings of its
// FramedContent and FramedContentAuthData.
type message struct {
	content      []byte
	auth         []byte
	group        []byte
	epoch        uint64
	senderType   uint8
	sender       uint32
	contentType  uint8
	proposal     *Proposal
	commit       *commit
	signature    []byte
	confirmation []byte
	membership   []byte
}

// Proposal is an add or remove proposal of the external sender.
type Proposal struct {
	ref    []byte
	add    *keyPackage
	remove uint32
}

// Ref returns the proposal reference.
func (p *Proposal) Ref() []byte { return p.ref }

// Added returns the user that the proposal adds.
func (p *Proposal) Added() (user uint64, ok bool) {
	if p.add == nil {
		return 0, false
	}
	return p.add.leaf.UserID(), true
}

type commit struct {
	refs [][]byte
	path *updatePath
}

type updatePath struct {
	leaf  *Leaf
	nodes []pathNode
}

type pathNode struct {
	encryption []byte
	secrets    []ciphertext
}

func (r *reader) message() *message {
	if r.u16() != protocolMLS10 || r.u16() != wirePublicMessage {
		r.bad = true
		return &message{}
	}
	start := r.b
	m := &message{group: r.vec(), epoch: r.u64(), senderType: r.u8()}
	if m.senderType != senderMember && m.senderType != senderExternal {
		r.bad = true
	}
	m.sender = r.u32()
	r.vec()
	m.contentType = r.u8()
	switch m.contentType {
	case contentProposal:
		m.proposal = r.proposal()
	case contentCommit:
		m.commit = r.commit()
	default:
		r.bad = true
	}
	if r.bad {
		return m
	}
	m.content = r.since(start)
	start = r.b
	m.signature = r.vec()
	if m.contentType == contentCommit {
		m.confirmation = r.vec()
	}
	if r.bad {
		return m
	}
	m.auth = r.since(start)
	if m.senderType == senderMember {
		m.membership = r.vec()
	}
	return m
}

func (r *reader) proposal() *Proposal {
	p := &Proposal{}
	switch r.u16() {
	case proposalAdd:
		p.add = r.keyPackage()
	case proposalRemove:
		p.remove = r.u32()
	default:
		r.bad = true
	}
	return p
}

func (r *reader) commit() *commit {
	c := &commit{}
	r.each(func(r *reader) {
		if r.u8() != referenceProposal {
			r.bad = true
		}
		c.refs = append(c.refs, r.vec())
	})
	if !r.flag() {
		return c
	}
	c.path = &updatePath{leaf: r.leaf()}
	r.each(func(r *reader) {
		n := pathNode{encryption: r.vec()}
		r.each(func(r *reader) { n.secrets = append(n.secrets, r.ciphertext()) })
		c.path.nodes = append(c.path.nodes, n)
	})
	return c
}

func (w *writer) commit(c *commit) {
	w.nested(func(w *writer) {
		for _, ref := range c.refs {
			w.u8(referenceProposal)
			w.vec(ref)
		}
	})
	w.flag(c.path != nil)
	if c.path == nil {
		return
	}
	w.raw(c.path.leaf.raw)
	w.nested(func(w *writer) {
		for _, n := range c.path.nodes {
			w.vec(n.encryption)
			w.nested(func(w *writer) {
				for _, s := range n.secrets {
					w.ciphertext(s)
				}
			})
		}
	})
}

// signed returns the FramedContentTBS. context is empty for the external sender.
func signed(content, context []byte) []byte {
	var w writer
	w.u16(protocolMLS10)
	w.u16(wirePublicMessage)
	w.raw(content)
	w.raw(context)
	return w.b
}

func (m *message) ref() []byte {
	var w writer
	w.u16(wirePublicMessage)
	w.raw(m.content)
	w.raw(m.auth)
	return refHash("Proposal Reference", w.b)
}

// ParseUpdate splits the payload of op 27. It holds either messages with proposals or
// the references of revoked proposals.
func ParseUpdate(payload []byte) (*Update, error) {
	r := reader{b: payload}
	u := &Update{Revoke: r.flag()}
	r.each(func(r *reader) {
		if u.Revoke {
			u.Refs = append(u.Refs, r.vec())
		} else {
			u.messages = append(u.messages, r.message())
		}
	})
	return u, r.end()
}

// Update is a change of the proposal set.
type Update struct {
	Revoke   bool
	Refs     [][]byte
	messages []*message
}

// Sender is the external sender of a group.
type Sender struct {
	signatureKey []byte
	extensions   []byte
}

// ParseSender reads an ExternalSender.
func ParseSender(pkg []byte) (*Sender, error) {
	r := reader{b: pkg}
	key := r.vec()
	r.credential()
	if err := r.end(); err != nil {
		return nil, err
	}
	if !validSignatureKey(key) {
		return nil, fmt.Errorf("%w: external sender key", ErrInvalid)
	}
	var w writer
	w.nested(func(w *writer) {
		w.u16(extensionExternalSenders)
		w.nested(func(w *writer) { w.vec(pkg) })
	})
	return &Sender{key, w.b}, nil
}
