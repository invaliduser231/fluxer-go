package mls

import (
	"bytes"
	"crypto/elliptic"
	"crypto/mldsa"
	"encoding/asn1"
	"encoding/binary"
	"errors"
	"slices"
	"strings"
	"testing"
)

type fixture struct {
	t      testing.TB
	id     []byte
	sender *ExternalSender
	parsed *Sender
}

func newFixture(t testing.TB) *fixture {
	t.Helper()
	sender, err := NewExternalSender()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseSender(sender.Package())
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{t, binary.BigEndian.AppendUint64(nil, 7), sender, parsed}
}

func (f *fixture) member(user uint64) *OwnKeyPackage {
	f.t.Helper()
	key, err := NewSigningKey()
	if err != nil {
		f.t.Fatal(err)
	}
	leaf, err := NewOwnLeaf(user, key)
	if err != nil {
		f.t.Fatal(err)
	}
	k, err := leaf.KeyPackage()
	if err != nil {
		f.t.Fatal(err)
	}
	return k
}

func (f *fixture) proposals(g *Group, messages ...[]byte) []*Proposal {
	f.t.Helper()
	u, err := ParseUpdate(EncodeProposals(messages...))
	if err != nil {
		f.t.Fatal(err)
	}
	p, err := g.Proposals(u)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

func (f *fixture) add(g *Group, k *OwnKeyPackage) []byte {
	f.t.Helper()
	m, err := f.sender.Add(f.id, g.epoch, k.Bytes())
	if err != nil {
		f.t.Fatal(err)
	}
	return m
}

func (f *fixture) commit(g *Group, p []*Proposal) *Pending {
	f.t.Helper()
	pending, err := g.Commit(p)
	if err != nil {
		f.t.Fatal(err)
	}
	return pending
}

// group returns n members in the same epoch. All direct paths have keys.
func (f *fixture) group(n int) []*Group {
	f.t.Helper()
	first := f.member(1)
	groups := []*Group{NewGroup(f.id, first.own, f.parsed)}
	var joiners []*OwnKeyPackage
	var messages [][]byte
	for i := 1; i < n; i++ {
		joiners = append(joiners, f.member(uint64(i+1)))
		messages = append(messages, f.add(groups[0], joiners[i-1]))
	}
	pending := f.commit(groups[0], f.proposals(groups[0], messages...))
	groups[0] = pending.Group
	for _, k := range joiners {
		g, err := Join(pending.Welcome, k, f.id, f.parsed)
		if err != nil {
			f.t.Fatal(err)
		}
		groups = append(groups, g)
	}
	for i := range groups {
		f.rotate(groups, i)
	}
	return groups
}

func (f *fixture) rotate(groups []*Group, committer int) []byte {
	f.t.Helper()
	pending := f.commit(groups[committer], nil)
	for i, g := range groups {
		if i == committer {
			groups[i] = pending.Group
			continue
		}
		next, err := g.Apply(pending.Commit, nil)
		if err != nil {
			f.t.Fatal(err)
		}
		groups[i] = next
	}
	return pending.Commit
}

func parseCommit(t *testing.T, commit []byte) *message {
	t.Helper()
	r := reader{b: commit}
	m := r.message()
	if err := r.end(); err != nil {
		t.Fatal(err)
	}
	return m
}

// A path may not change the credential or the signature key of the committer. The
// commit signature is not checked here, so the path has to fail on its own.
func TestPathKeepsIdentity(t *testing.T) {
	f := newFixture(t)
	groups := f.group(3)
	other := f.member(1)
	receive := func(change func(evil *Group)) error {
		evil := *groups[0]
		evil.tree = evil.tree.clone()
		change(&evil)
		m := parseCommit(t, f.commit(&evil, nil).Commit)
		n := groups[1].next(groups[1].tree.clone())
		_, err := n.receive(groups[1], m, nil)
		return err
	}
	if err := receive(func(*Group) {}); err != nil {
		t.Fatalf("honest path: %v", err)
	}
	if err := receive(func(g *Group) { g.key = other.own.key }); !errors.Is(err, ErrInvalid) {
		t.Errorf("another signature key: %v", err)
	}
	if err := receive(func(g *Group) {
		leaf := *g.tree.leaf(0)
		leaf.identity = binary.BigEndian.AppendUint64(nil, 99)
		g.tree.nodes[0] = node{leaf: &leaf}
	}); !errors.Is(err, ErrInvalid) {
		t.Errorf("another credential: %v", err)
	}
}

func TestRefusedCommits(t *testing.T) {
	f := newFixture(t)
	groups := f.group(4)
	replayed := f.rotate(groups, 2)
	rotation := f.commit(groups[0], nil).Commit
	joiner := f.proposals(groups[0], f.add(groups[0], f.member(9)))
	addition := f.commit(groups[0], joiner).Commit

	// A member that signs for another one. It knows the membership key.
	impostor := *groups[2]
	impostor.index = 0

	// A member that signs a wrong confirmation tag.
	m := parseCommit(t, rotation)
	content := signed(m.content, groups[0].context())
	var auth writer
	auth.vec(m.signature)
	auth.vec(make([]byte, SecretSize))
	unconfirmed := writer{signed(m.content, nil)}
	unconfirmed.raw(auth.b)
	unconfirmed.vec(mac(groups[0].secrets.membership, content, auth.b))

	apply := func(commit []byte, proposals []*Proposal) error {
		_, err := groups[1].Apply(commit, proposals)
		return err
	}
	if err := errors.Join(apply(rotation, nil), apply(addition, joiner)); err != nil {
		t.Fatalf("good commits: %v", err)
	}
	for name, tt := range map[string]struct {
		commit    []byte
		proposals []*Proposal
	}{
		"missing proposal":    {rotation, joiner},
		"unexpected proposal": {addition, nil},
		"replayed":            {replayed, nil},
		"impostor":            {f.commit(&impostor, joiner).Commit, joiner},
		"confirmation tag":    {unconfirmed.b, nil},
		"own leaf":            {f.commit(groups[1], nil).Commit, nil},
		"another group":       {f.commit(f.group(2)[0], nil).Commit, nil},
	} {
		if err := apply(tt.commit, tt.proposals); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for i := 0; i < len(rotation); i += 97 {
		damaged := bytes.Clone(rotation)
		damaged[i] ^= 0x10
		if apply(damaged, nil) == nil {
			t.Errorf("a commit damaged at %d was applied", i)
		}
	}
}

// The path of a member with a wrong parent hash or a missing ciphertext.
func TestRefusedPaths(t *testing.T) {
	f := newFixture(t)
	groups := f.group(4)
	receive := func(change func(p *updatePath)) error {
		m := parseCommit(t, f.commit(groups[0], nil).Commit)
		change(m.commit.path)
		n := groups[1].next(groups[1].tree.clone())
		_, err := n.receive(groups[1], m, nil)
		return err
	}
	if err := receive(func(*updatePath) {}); err != nil {
		t.Fatalf("good path: %v", err)
	}
	other := f.member(9).pkg.init
	wrongHash := func(p *updatePath) {
		leaf, err := newLeaf(leafParams{
			encryption: p.leaf.encryption, user: 1, source: sourceCommit,
			parentHash: make([]byte, SecretSize), group: f.id,
		}, groups[0].key)
		if err != nil {
			t.Fatal(err)
		}
		p.leaf = leaf
	}
	if err := receive(wrongHash); err == nil || !strings.HasSuffix(err.Error(), ": parent hash") {
		t.Errorf("parent hash: %v", err)
	}
	for name, change := range map[string]func(p *updatePath){
		"short":            func(p *updatePath) { p.nodes = p.nodes[:1] },
		"another key":      func(p *updatePath) { p.nodes[1].encryption = other },
		"no ciphertext":    func(p *updatePath) { p.nodes[1].secrets = nil },
		"extra ciphertext": func(p *updatePath) { p.nodes[0].secrets = append(p.nodes[0].secrets, p.nodes[0].secrets...) },
		"key package leaf": func(p *updatePath) { p.leaf = groups[0].tree.leaf(3) },
	} {
		if err := receive(change); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestRefusedKeyPackages(t *testing.T) {
	f := newFixture(t)
	g := f.group(2)[0]
	k := f.member(9)
	add := func(keyPackage []byte) error {
		m, err := f.sender.propose(f.id, g.epoch, []byte{0, proposalAdd}, keyPackage)
		if err != nil {
			t.Fatal(err)
		}
		u, err := ParseUpdate(EncodeProposals(m))
		if err != nil {
			return err
		}
		_, err = g.Proposals(u)
		return err
	}
	encode := func(suite uint16, init []byte, leaf *Leaf) []byte {
		var w writer
		w.u16(protocolMLS10)
		w.u16(suite)
		w.vec(init)
		w.raw(leaf.raw)
		w.vec(nil)
		signature, err := k.own.key.sign("KeyPackageTBS", w.b)
		if err != nil {
			t.Fatal(err)
		}
		w.vec(signature)
		return w.b
	}
	if err := errors.Join(add(k.Bytes()), add(encode(Suite, k.pkg.init, k.pkg.leaf))); err != nil {
		t.Fatalf("good key package: %v", err)
	}
	other := f.member(8)
	unsigned := bytes.Clone(k.Bytes())
	unsigned[len(unsigned)-1] ^= 1
	for name, b := range map[string][]byte{
		"signature":   unsigned,
		"suite":       encode(9, k.pkg.init, k.pkg.leaf),
		"reused key":  encode(Suite, k.pkg.leaf.encryption, k.pkg.leaf),
		"init key":    encode(Suite, k.pkg.init[1:], k.pkg.leaf),
		"other leaf":  encode(Suite, k.pkg.init, other.pkg.leaf),
		"commit leaf": encode(Suite, k.pkg.init, g.tree.leaf(1)),
	} {
		if err := add(b); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Welcomes of a dishonest member. Its signature is good.
func TestRefusedWelcomes(t *testing.T) {
	f := newFixture(t)
	groups := f.group(3)
	joiner := f.member(9)
	proposals := f.proposals(groups[0], f.add(groups[0], joiner))
	join := func(welcome []byte) error {
		_, err := Join(welcome, joiner, f.id, f.parsed)
		return err
	}
	good := f.commit(groups[0], proposals)
	if err := join(good.Welcome); err != nil {
		t.Fatalf("good welcome: %v", err)
	}
	unconfirmed, err := good.Group.welcome(make([]byte, SecretSize), proposals, []uint32{3}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := join(unconfirmed); !errors.Is(err, ErrInvalid) {
		t.Errorf("wrong confirmation tag: %v", err)
	}
	forged := *groups[0]
	forged.tree = forged.tree.clone()
	leaf := *forged.tree.leaf(1)
	leaf.raw = bytes.Clone(leaf.raw)
	leaf.raw[len(leaf.raw)-1] ^= 1
	forged.tree.nodes[2] = node{leaf: &leaf}
	forged.tree.dirty(1)
	if err := join(f.commit(&forged, proposals).Welcome); !errors.Is(err, ErrInvalid) {
		t.Errorf("forged member: %v", err)
	}
	other := newFixture(t)
	hijacked := *groups[0]
	hijacked.sender = other.parsed
	if err := join(f.commit(&hijacked, proposals).Welcome); !errors.Is(err, ErrInvalid) {
		t.Errorf("another external sender: %v", err)
	}
}

// Members have to agree on which signatures are valid, so the second form of an ECDSA
// signature is refused as in libdave.
func TestSignatureIsNotMalleable(t *testing.T) {
	key, err := NewSigningKey()
	if err != nil {
		t.Fatal(err)
	}
	signature, err := key.sign("test", []byte("content"))
	if err != nil {
		t.Fatal(err)
	}
	if !verify(key.public, "test", []byte("content"), signature) {
		t.Fatal("good signature refused")
	}
	var parsed ecdsaSignature
	if _, err := asn1.Unmarshal(signature[mldsa.MLDSA65SignatureSize:], &parsed); err != nil {
		t.Fatal(err)
	}
	parsed.S.Sub(elliptic.P256().Params().N, parsed.S)
	high, err := asn1.Marshal(parsed)
	if err != nil {
		t.Fatal(err)
	}
	if verify(key.public, "test", []byte("content"), append(signature[:mldsa.MLDSA65SignatureSize:mldsa.MLDSA65SignatureSize], high...)) {
		t.Error("high S accepted")
	}
	for name, ok := range map[string]bool{
		"label":     verify(key.public, "other", []byte("content"), signature),
		"content":   verify(key.public, "test", []byte("contents"), signature),
		"truncated": verify(key.public, "test", []byte("content"), signature[:mldsa.MLDSA65SignatureSize]),
	} {
		if ok {
			t.Errorf("wrong %s accepted", name)
		}
	}
}

func TestRefusedTrees(t *testing.T) {
	f := newFixture(t)
	groups := f.group(5)
	g := f.commit(groups[0], f.proposals(groups[0], f.add(groups[0], f.member(9)))).Group
	valid := func(change func(t *tree)) error {
		c := g.tree.clone()
		change(c)
		for x := range c.nodes {
			c.nodes[x].hash = nil
		}
		c.hash(c.root())
		return c.validate(f.id)
	}
	if err := valid(func(*tree) {}); err != nil {
		t.Fatalf("good tree: %v", err)
	}
	if len(g.tree.nodes[g.tree.root()].parent.unmerged) == 0 {
		t.Fatal("the tree has no unmerged leaves")
	}
	if err := valid(func(t *tree) {
		p := *t.nodes[1].parent
		p.encryption = p.encryption[1:]
		t.nodes[1].parent = &p
	}); err == nil || !strings.HasSuffix(err.Error(), ": parent encryption key") {
		t.Errorf("parent key: %v", err)
	}
	unmerged := func(leaves ...uint32) func(*tree) {
		return func(t *tree) {
			p := *t.nodes[t.root()].parent
			p.unmerged = leaves
			t.nodes[t.root()].parent = &p
		}
	}
	for name, change := range map[string]func(*tree){
		"swapped leaves":     func(t *tree) { t.nodes[0], t.nodes[2] = t.nodes[2], t.nodes[0] },
		"duplicate leaf":     func(t *tree) { t.nodes[14] = t.nodes[0] },
		"missing parent":     func(t *tree) { t.nodes[1] = node{} },
		"moved parent":       func(t *tree) { t.nodes[1], t.nodes[5] = t.nodes[5], t.nodes[1] },
		"no unmerged leaves": unmerged(),
		"blank unmerged":     unmerged(7),
		"outside unmerged":   unmerged(1 << 30),
		"unsorted unmerged":  unmerged(5, 4),
	} {
		if err := valid(change); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestLargeGroup(t *testing.T) {
	f := newFixture(t)
	groups := f.group(33)
	remove := func(leaves ...uint32) {
		t.Helper()
		var messages [][]byte
		for _, i := range leaves {
			m, err := f.sender.Remove(f.id, groups[0].epoch, i)
			if err != nil {
				t.Fatal(err)
			}
			messages = append(messages, m)
		}
		pending := f.commit(groups[0], f.proposals(groups[0], messages...))
		var next []*Group
		for _, g := range groups {
			if slices.Contains(leaves, g.index) {
				if _, err := g.Apply(pending.Commit, f.proposals(g, messages...)); err == nil {
					t.Error("a removed member applied the commit")
				}
			} else if g.index == 0 {
				next = append(next, pending.Group)
			} else {
				n, err := g.Apply(pending.Commit, f.proposals(g, messages...))
				if err != nil {
					t.Fatal(err)
				}
				next = append(next, n)
			}
		}
		groups = next
	}
	remove(32)
	if n := groups[0].tree.leaves(); n != 32 {
		t.Errorf("%d leaves after truncation", n)
	}
	remove(5, 6, 9, 17, 18, 19, 20)
	f.rotate(groups, 7)
	for _, g := range groups {
		if !bytes.Equal(g.Authenticator(), groups[0].Authenticator()) {
			t.Fatalf("member %d has another epoch", g.index)
		}
	}
}

func TestVarints(t *testing.T) {
	for _, n := range []int{0, 1, 63, 64, 16383, 16384, 100000} {
		var w writer
		w.vec(make([]byte, n))
		r := reader{b: w.b}
		if got := r.vec(); len(got) != n || r.end() != nil {
			t.Errorf("vector of %d bytes became %d", n, len(got))
		}
	}
	for _, bad := range [][]byte{{0x40, 1, 0}, {0x80, 0, 0, 1, 0}, {0xc0}, {0x40}, {1}} {
		if r := (reader{b: bad}); r.vec() != nil || !r.bad {
			t.Errorf("%x was accepted", bad)
		}
	}
}

func FuzzMessage(f *testing.F) {
	x := newFixture(f)
	groups := x.group(3)
	add := x.add(groups[0], x.member(9))
	f.Add(add)
	f.Add(x.commit(groups[0], x.proposals(groups[0], add)).Commit)
	f.Add(x.commit(groups[0], nil).Commit)
	f.Fuzz(func(t *testing.T, b []byte) {
		r := reader{b: b}
		m := r.message()
		if r.end() != nil {
			return
		}
		if m.commit != nil {
			var w writer
			w.commit(m.commit)
			if !bytes.HasSuffix(m.content, w.b) {
				t.Error("the commit changed")
			}
		}
		ParseUpdate(EncodeProposals(b))
		groups[1].Apply(b, nil)
	})
}

func FuzzTree(f *testing.F) {
	x := newFixture(f)
	groups := x.group(3)
	for _, g := range []*Group{groups[0], x.commit(groups[0], x.proposals(groups[0], x.add(groups[0], x.member(9)))).Group} {
		var w writer
		w.tree(g.tree)
		f.Add(w.b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		r := reader{b: b}
		tr := r.tree()
		if r.end() != nil {
			return
		}
		var w writer
		w.tree(tr)
		if !bytes.Equal(w.b, b) {
			t.Error("the tree changed")
		}
		tr.hash(tr.root())
		tr.validate(x.id)
	})
}

func FuzzGroupInfo(f *testing.F) {
	x := newFixture(f)
	g := x.group(2)[0]
	info, err := g.groupInfo(make([]byte, SecretSize))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(info)
	f.Fuzz(func(t *testing.T, b []byte) {
		if info, err := parseGroupInfo(b, x.id, x.parsed); err == nil {
			info.verify(x.id)
		}
	})
}

func FuzzWelcome(f *testing.F) {
	x := newFixture(f)
	k := x.member(9)
	g := x.group(2)[0]
	f.Add(x.commit(g, x.proposals(g, x.add(g, k))).Welcome)
	f.Fuzz(func(t *testing.T, b []byte) {
		if g, err := Join(b, k, x.id, x.parsed); err == nil && g.epoch == 0 {
			t.Error("joined epoch 0")
		}
	})
}
