package dave

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/invaliduser231/fluxer-go/voice/dave/davetest"
)

func goPeers(t testing.TB, from, n int) []peer {
	t.Helper()
	var out []peer
	for i := range n {
		out = append(out, newGoPeer(t, from+i))
	}
	return out
}

// eachRoom runs a scenario with sessions only, and with every second member in libdave.
func eachRoom(t *testing.T, scenario func(t *testing.T, r *room, peers func(n int) []peer)) {
	t.Run("go", func(t *testing.T) {
		scenario(t, newRoom(t), func(n int) []peer { return goPeers(t, 0, n) })
	})
	t.Run("libdave", func(t *testing.T) {
		t.Parallel()
		l := startLibdave(t)
		scenario(t, newRoom(t), func(n int) []peer { return mixedPeers(t, l, n) })
	})
}

func TestCreators(t *testing.T) {
	for winner := range 2 {
		t.Run(fmt.Sprint(winner), func(t *testing.T) {
			eachRoom(t, func(t *testing.T, r *room, peers func(int) []peer) {
				r.bootstrap(peers(2), winner)
				for i := range 12 {
					r.transition(nil, nil, i%2)
				}
			})
		})
	}
}

func TestJoinsAndLeaves(t *testing.T) {
	eachRoom(t, func(t *testing.T, r *room, peers func(int) []peer) {
		p := peers(10)
		r.bootstrap(p[:3], 1)
		r.transition(p[3:4], nil, 0)
		r.transition(p[4:8], nil, 1)
		r.transition(nil, p[1:2], 0)
		r.transition(nil, nil, 1)
		r.transition(p[1:2], p[4:6], 2)
		r.transition(p[8:10], nil, 3)
		r.transition(nil, p[6:10], 1)
		r.transition(nil, nil, 0)
		r.transition(p[4:6], p[0:1], 1)
		r.transition(p[6:10], nil, 2)
		r.transition(nil, p[2:3], 0)
	})
}

func TestReplacedConnection(t *testing.T) {
	eachRoom(t, func(t *testing.T, r *room, peers func(int) []peer) {
		p := peers(4)
		r.bootstrap(p, 0)
		r.transition(p[1:3], p[1:3], 0)
		r.transition(p[0:1], p[0:1], 1)
	})
}

// A candidate that arrives before the first commit extends the proposal set of the
// others.
func TestLateCandidate(t *testing.T) {
	eachRoom(t, func(t *testing.T, r *room, peers func(int) []peer) {
		p := peers(3)
		packages := r.keyPackages(p)
		var adds []davetest.Proposal
		for _, k := range packages {
			add, err := r.server.Add(0, k)
			r.must(err, "add")
			adds = append(adds, add)
		}
		for i := range 2 {
			r.must(p[i].prepare(1), "prepare")
			_, err := p[i].proposals(davetest.Append(adds[1-i]), users(p))
			r.must(err, "first proposals")
		}
		accepted, err := p[0].proposals(davetest.Append(adds[2]), users(p))
		r.must(err, "late proposal")
		commit, welcome, err := davetest.Split(accepted)
		r.must(err, "split")
		r.must(p[0].commit(commit), "commit")
		r.leaves, r.members, r.epoch = p, p, 1
		r.admit(p[1], welcome, packages[1], p)
		r.admit(p[2], welcome, packages[2], p)
		r.check()
	})
}

// One of two joiners and one member leave after the members have committed.
func TestChangedProposals(t *testing.T) {
	eachRoom(t, func(t *testing.T, r *room, peers func(int) []peer) {
		p := peers(7)
		r.bootstrap(p[:4], 0)
		r.transition(nil, nil, 1)

		proposals, packages := r.propose(p[4:6], nil)
		var stale [][]byte
		for _, m := range r.members {
			out, err := m.proposals(davetest.Append(proposals...), users(p))
			r.must(err, "proposals")
			commit, _, err := davetest.Split(out)
			r.must(err, "split")
			stale = append(stale, commit)
		}
		revoke, err := davetest.Revoke(proposals[1])
		r.must(err, "revoke")
		remove, err := r.server.Remove(r.epoch, uint32(slices.Index(r.leaves, p[3])))
		r.must(err, "remove")
		remaining := p[:3]
		var accepted []byte
		for _, m := range remaining {
			_, err := m.proposals(revoke, users(p))
			r.must(err, "revoke")
			accepted, err = m.proposals(davetest.Append(remove), users(p))
			r.must(err, "remove")
		}
		for i, m := range remaining {
			if m.commit(stale[i]) == nil || m.commit(stale[(i+1)%3]) == nil {
				t.Fatal("a commit for the old proposals was applied")
			}
		}
		r.leaves = slices.DeleteFunc(r.leaves, func(q peer) bool { return q == p[5] })
		r.leaves[slices.Index(r.leaves, p[3])] = p[4]
		r.leaves = r.leaves[:4]
		r.accept(accepted, remaining, p[4:5], packages[:1])
		r.transition(p[5:7], nil, 1)
	})
}

// A member that cannot apply a commit resets, is removed and added again.
func TestRecovery(t *testing.T) {
	eachRoom(t, func(t *testing.T, r *room, peers func(int) []peer) {
		p := peers(4)
		r.bootstrap(p, 0)
		for _, broken := range []int{2, 1} {
			var out []byte
			for _, m := range p {
				var err error
				out, err = m.proposals(davetest.Append(), nil)
				r.must(err, "proposals")
			}
			commit, _, err := davetest.Split(out)
			r.must(err, "split")
			damaged := bytes.Clone(commit)
			damaged[len(damaged)-1] ^= 1
			if p[broken].commit(damaged) == nil {
				t.Fatal("a damaged commit was applied")
			}
			for i, m := range p {
				if i != broken {
					r.must(m.commit(commit), "commit")
				}
			}
			r.epoch++
			r.transition(p[broken:broken+1], p[broken:broken+1], 0)
		}
	})
}

// session returns two established members and the server.
func session(t *testing.T) (a, b *goPeer, r *room) {
	t.Helper()
	p := goPeers(t, 0, 2)
	r = newRoom(t)
	r.bootstrap(p, 0)
	return p[0].(*goPeer), p[1].(*goPeer), r
}

func TestExternalSenderIsPinned(t *testing.T) {
	a, _, r := session(t)
	other, err := davetest.NewServer(testGroup)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetExternalSender(r.server.ExternalSender()); err != nil {
		t.Errorf("same sender: %v", err)
	}
	for _, when := range []string{"in a group", "after a reset"} {
		if err := a.SetExternalSender(other.ExternalSender()); err != ErrExternalSender {
			t.Errorf("another sender %s: %v", when, err)
		}
		a.Reset()
	}
}

func TestRefusedProposals(t *testing.T) {
	a, b, r := session(t)
	joiner := newGoPeer(t, 9)
	k, err := joiner.KeyPackage()
	if err != nil {
		t.Fatal(err)
	}
	stranger, err := davetest.NewServer(testGroup)
	if err != nil {
		t.Fatal(err)
	}
	proposal := func(p davetest.Proposal, err error) []byte {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return davetest.Append(p)
	}
	own, err := a.KeyPackage()
	if err != nil {
		t.Fatal(err)
	}
	known := []uint64{a.user(), b.user(), joiner.user()}
	good := proposal(r.server.Add(1, k))
	damaged := bytes.Clone(good)
	damaged[len(damaged)-1] ^= 1
	for name, tt := range map[string]struct {
		payload []byte
		known   []uint64
		want    error
	}{
		"unknown member":   {good, known[:2], ErrUnknownMember},
		"another signer":   {proposal(stranger.Add(1, k)), known, ErrInvalid},
		"damaged":          {damaged, known, ErrInvalid},
		"past epoch":       {proposal(r.server.Add(0, k)), known, ErrInvalid},
		"future epoch":     {proposal(r.server.Add(2, k)), known, ErrInvalid},
		"present member":   {proposal(r.server.Add(1, own)), known, ErrInvalid},
		"no such leaf":     {proposal(r.server.Remove(1, 7)), known, ErrInvalid},
		"huge leaf":        {proposal(r.server.Remove(1, 1<<31+1)), known, ErrInvalid},
		"unknown revoke":   {append([]byte{1, 49, 48}, make([]byte, 48)...), known, ErrInvalid},
		"trailing byte":    {append(bytes.Clone(good), 0), known, ErrMalformed},
		"truncated":        {good[:len(good)-1], known, ErrMalformed},
		"empty":            {nil, known, ErrMalformed},
		"too large":        {make([]byte, maxInputSize+1), known, ErrTooLarge},
		"commit as add":    {good[:1], known, ErrMalformed},
		"flag is not bool": {append([]byte{2}, good[1:]...), known, ErrMalformed},
	} {
		if out, err := a.proposals(tt.payload, tt.known); !errors.Is(err, tt.want) || out != nil {
			t.Errorf("%s: %d bytes, %v, want %v", name, len(out), err, tt.want)
		}
	}
	// The session still works and its proposal set is still empty.
	r.transition([]peer{joiner}, nil, 0)
}

func TestUnchangedProposalsKeepTheCommit(t *testing.T) {
	a, _, r := session(t)
	joiner := newGoPeer(t, 9)
	proposals, _ := r.propose([]peer{joiner}, nil)
	known := []uint64{joiner.user()}
	want, err := a.proposals(davetest.Append(proposals...), known)
	if err != nil {
		t.Fatal(err)
	}
	empty, err := davetest.Revoke()
	if err != nil {
		t.Fatal(err)
	}
	for name, payload := range map[string][]byte{
		"empty revoke": empty, "empty update": davetest.Append(), "repeated proposal": davetest.Append(proposals...),
	} {
		if got, err := a.proposals(payload, known); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s: another commit, %v", name, err)
		}
	}
}

func TestRemovedMember(t *testing.T) {
	a, b, r := session(t)
	remove, err := r.server.Remove(1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := b.proposals(davetest.Append(remove), nil); out != nil || err != nil {
		t.Fatalf("own removal: %d bytes, %v", len(out), err)
	}
	commit, err := a.proposals(davetest.Append(remove), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.commit(commit); !errors.Is(err, ErrRemoved) {
		t.Fatalf("commit with own removal: %v", err)
	}
}

func TestRefusedWelcomes(t *testing.T) {
	a, _, r := session(t)
	joiner := newGoPeer(t, 9)
	proposals, packages := r.propose([]peer{joiner}, nil)
	out, err := a.proposals(davetest.Append(proposals...), []uint64{joiner.user()})
	if err != nil {
		t.Fatal(err)
	}
	_, welcome, err := davetest.Split(out)
	if err != nil {
		t.Fatal(err)
	}
	if err := joiner.welcome(welcome, []uint64{a.user()}); !errors.Is(err, ErrUnknownMember) {
		t.Errorf("unknown member: %v", err)
	}
	if err := joiner.welcome(append(bytes.Clone(welcome), 0), r.known()); !errors.Is(err, ErrMalformed) {
		t.Errorf("trailing byte: %v", err)
	}
	for _, at := range []int{0, 5, 100, len(welcome) / 2, len(welcome) - 1} {
		damaged := bytes.Clone(welcome)
		damaged[at] ^= 0x40
		if joiner.welcome(damaged, r.known()) == nil {
			t.Errorf("a welcome damaged at %d was accepted", at)
		}
	}
	if joiner.Epoch() != 0 || joiner.Members() != nil {
		t.Error("a refused welcome changed the session")
	}
	if err := joiner.welcome(welcome, r.known()); err != nil {
		t.Errorf("good welcome: %v", err)
	}
	if err := joiner.welcome(welcome, r.known()); err != ErrHasGroup {
		t.Errorf("second welcome: %v", err)
	}
	joiner.Reset()
	if _, err := joiner.KeyPackage(); err != nil {
		t.Fatal(err)
	}
	if err := joiner.welcome(welcome, r.known()); !errors.Is(err, ErrInvalid) {
		t.Errorf("welcome for an old key package: %v", err)
	}
	if len(packages) != 1 {
		t.Errorf("%d key packages", len(packages))
	}
}

func (r *room) known() []uint64 { return users(r.leaves) }

func TestSessionOrder(t *testing.T) {
	s := newGoPeer(t, 1)
	if err := s.PrepareEpoch(1); err != ErrNoExternalSender {
		t.Errorf("prepare without sender: %v", err)
	}
	if _, err := s.proposals([]byte{0, 0}, nil); err != ErrNoGroup {
		t.Errorf("proposals without group: %v", err)
	}
	if err := s.commit(nil); err != ErrNoGroup {
		t.Errorf("commit without group: %v", err)
	}
	if err := s.welcome(nil, nil); err != ErrNoExternalSender {
		t.Errorf("welcome without sender: %v", err)
	}
	if _, err := s.SenderKey(s.user()); err != ErrNoGroup {
		t.Errorf("key without group: %v", err)
	}
	a, _, _ := session(t)
	for epoch, want := range map[uint64]error{0: ErrEpoch, 2: nil, 3: ErrEpoch} {
		if err := a.PrepareEpoch(epoch); err != want {
			t.Errorf("prepare epoch %d: %v", epoch, err)
		}
	}
	if _, err := a.SenderKey(12); err != ErrUnknownMember {
		t.Errorf("key of a stranger: %v", err)
	}
	if err := a.PrepareEpoch(1); err != nil || a.Epoch() != 0 {
		t.Errorf("a new group keeps epoch %d, %v", a.Epoch(), err)
	}
}

func TestSigningKeyStorage(t *testing.T) {
	key, err := NewSigningKey()
	if err != nil {
		t.Fatal(err)
	}
	b := key.Bytes()
	again, err := ParseSigningKey(b)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again.PublicKey(), key.PublicKey()) || !bytes.Equal(again.Bytes(), b) {
		t.Error("the key changed")
	}
	for _, bad := range [][]byte{nil, b[:82], append(bytes.Clone(b), 0), append(bytes.Clone(b[:32]), make([]byte, 51)...)} {
		if _, err := ParseSigningKey(bad); err == nil {
			t.Errorf("a key of %d bytes was accepted", len(bad))
		}
	}
}

func TestSecretsAreNotPrinted(t *testing.T) {
	a, b, _ := session(t)
	key, err := a.SenderKey(a.user())
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []any{a.key, key, a.Session, a.encryptor, a.decryptors[b.user()]} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
			if got := fmt.Sprintf(verb, v); !strings.HasPrefix(got, "dave.") || len(got) > 20 {
				t.Errorf("%s of %T: %s", verb, v, got)
			}
		}
	}
}
