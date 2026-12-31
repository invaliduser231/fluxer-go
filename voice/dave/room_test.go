package dave

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/invaliduser231/fluxer-go/voice/dave/davetest"
)

const testGroup = 1_420_070_400_000_000_001

// peer is a member of a test room: a Session or a libdave session.
type peer interface {
	user() uint64
	start(sender []byte) error
	keyPackage() ([]byte, error)
	prepare(epoch uint64) error
	proposals(payload []byte, known []uint64) ([]byte, error)
	commit(commit []byte) error
	welcome(welcome []byte, known []uint64) error
	code() (string, error)
	// sendKey and receiveKey install the media keys of the current epoch.
	sendKey() error
	receiveKey(from uint64) error
	encrypt(codec Codec, frame []byte) ([]byte, error)
	decrypt(from uint64, codec Codec, frame []byte) ([]byte, error)
}

type goPeer struct {
	*Session
	encryptor  *Encryptor
	decryptors map[uint64]*Decryptor
}

func newGoPeer(t testing.TB, n int) *goPeer {
	t.Helper()
	s, err := NewSession(Config{GroupID: testGroup, UserID: fmt.Sprint(1000 + n), ConnectionID: fmt.Sprintf("go-%d", n)})
	if err != nil {
		t.Fatal(err)
	}
	return &goPeer{s, NewEncryptor(), map[uint64]*Decryptor{}}
}

func (p *goPeer) user() uint64 { return p.UserID() }

func (p *goPeer) start(sender []byte) error {
	return errors.Join(p.Reset(), p.SetExternalSender(sender))
}

func (p *goPeer) keyPackage() ([]byte, error) { return p.KeyPackage() }

func (p *goPeer) prepare(epoch uint64) error { return p.PrepareEpoch(epoch) }

func (p *goPeer) proposals(payload []byte, known []uint64) ([]byte, error) {
	return p.ProcessProposals(payload, among(known))
}

func (p *goPeer) commit(commit []byte) error { return p.ProcessCommit(commit) }

func (p *goPeer) welcome(welcome []byte, known []uint64) error {
	return p.ProcessWelcome(welcome, among(known))
}

func (p *goPeer) code() (string, error) { return p.PrivacyCode() }

func (p *goPeer) sendKey() error {
	key, err := p.SenderKey(p.UserID())
	p.encryptor.SetKey(key)
	return err
}

func (p *goPeer) receiveKey(from uint64) error {
	key, err := p.SenderKey(from)
	if p.decryptors[from] == nil {
		p.decryptors[from] = NewDecryptor()
	}
	p.decryptors[from].SetKey(key)
	return err
}

func (p *goPeer) encrypt(codec Codec, frame []byte) ([]byte, error) {
	return p.encryptor.Encrypt(codec, frame)
}

func (p *goPeer) decrypt(from uint64, codec Codec, frame []byte) ([]byte, error) {
	return p.decryptors[from].Decrypt(codec, frame)
}

func among(users []uint64) func(uint64) bool {
	return func(user uint64) bool { return slices.Contains(users, user) }
}

// room plays the voice server for a group of peers.
type room struct {
	t       testing.TB
	server  *davetest.Server
	epoch   uint64
	leaves  []peer
	members []peer
	frames  map[Codec][][]byte
}

func newRoom(t testing.TB) *room {
	t.Helper()
	server, err := davetest.NewServer(testGroup)
	if err != nil {
		t.Fatal(err)
	}
	return &room{t: t, server: server, frames: testFrames()}
}

func (r *room) must(err error, what string) {
	r.t.Helper()
	if err != nil {
		r.t.Fatalf("epoch %d: %s: %v", r.epoch, what, err)
	}
}

func users(peers []peer) []uint64 {
	var out []uint64
	for _, p := range peers {
		out = append(out, p.user())
	}
	return out
}

func (r *room) keyPackages(peers []peer) [][]byte {
	r.t.Helper()
	var out [][]byte
	for _, p := range peers {
		r.must(p.start(r.server.ExternalSender()), "external sender")
		k, err := p.keyPackage()
		r.must(err, "key package")
		out = append(out, k)
	}
	return out
}

// bootstrap creates the group. The commit of the peer at winner is accepted.
func (r *room) bootstrap(peers []peer, winner int) {
	r.t.Helper()
	packages := r.keyPackages(peers)
	adds := make([]davetest.Proposal, len(peers))
	for i, k := range packages {
		add, err := r.server.Add(0, k)
		r.must(err, "add")
		adds[i] = add
	}
	var accepted []byte
	for i, p := range peers {
		r.must(p.prepare(1), "prepare")
		out, err := p.proposals(davetest.Append(slices.Delete(slices.Clone(adds), i, i+1)...), users(peers))
		r.must(err, "proposals")
		if i == winner {
			accepted = out
		}
	}
	commit, welcome, err := davetest.Split(accepted)
	r.must(err, "split")
	r.must(peers[winner].commit(commit), "own commit")
	r.leaves = []peer{peers[winner]}
	for i, p := range peers {
		if i == winner {
			continue
		}
		r.leaves = append(r.leaves, p)
		r.admit(p, welcome, packages[i], peers)
	}
	r.members, r.epoch = peers, 1
	r.check()
}

func (r *room) admit(p peer, welcome, keyPackage []byte, known []peer) {
	r.t.Helper()
	w, err := davetest.WelcomeFor(welcome, keyPackage)
	r.must(err, "welcome for")
	r.must(p.welcome(w, users(known)), "welcome")
}

// transition commits a change. All members build a commit, the one of the peer at winner
// among the remaining members is accepted.
func (r *room) transition(add, remove []peer, winner int) {
	r.t.Helper()
	proposals, packages := r.propose(add, remove)
	remaining := slices.DeleteFunc(slices.Clone(r.members), func(p peer) bool { return slices.Contains(remove, p) })
	known := slices.Concat(r.members, add)
	var accepted []byte
	for i, p := range remaining {
		r.must(p.prepare(r.epoch+1), "prepare")
		out, err := p.proposals(davetest.Append(proposals...), users(known))
		r.must(err, "proposals")
		if i == winner {
			accepted = out
		}
	}
	r.accept(accepted, remaining, add, packages)
}

func (r *room) propose(add, remove []peer) ([]davetest.Proposal, [][]byte) {
	r.t.Helper()
	var proposals []davetest.Proposal
	for _, p := range remove {
		i := slices.Index(r.leaves, p)
		out, err := r.server.Remove(r.epoch, uint32(i))
		r.must(err, "remove")
		proposals = append(proposals, out)
		r.leaves[i] = nil
	}
	packages := r.keyPackages(add)
	for i, k := range packages {
		out, err := r.server.Add(r.epoch, k)
		r.must(err, "add")
		proposals = append(proposals, out)
		r.place(add[i])
	}
	return proposals, packages
}

func (r *room) place(p peer) {
	if i := slices.Index(r.leaves, nil); i >= 0 {
		r.leaves[i] = p
	} else {
		r.leaves = append(r.leaves, p)
	}
}

func (r *room) accept(payload []byte, remaining, add []peer, packages [][]byte) {
	r.t.Helper()
	commit, welcome, err := davetest.Split(payload)
	r.must(err, "split")
	if (welcome != nil) != (len(add) > 0) {
		r.t.Fatalf("epoch %d: welcome does not match %d joiners", r.epoch, len(add))
	}
	r.members = slices.Concat(remaining, add)
	for _, p := range remaining {
		r.must(p.commit(commit), "commit")
	}
	for i, p := range add {
		r.admit(p, welcome, packages[i], r.members)
	}
	r.epoch++
	r.check()
}

// check compares the privacy codes and sends frames of every codec between all peers.
func (r *room) check() {
	r.t.Helper()
	want, err := r.members[0].code()
	r.must(err, "privacy code")
	for _, p := range r.members {
		code, err := p.code()
		r.must(err, "privacy code")
		if code != want {
			r.t.Fatalf("epoch %d: privacy codes %s and %s differ", r.epoch, code, want)
		}
		if s, ok := p.(*goPeer); ok {
			var got []uint64
			for _, m := range s.Members() {
				got = append(got, m.UserID)
			}
			if !slices.Equal(got, users(slices.DeleteFunc(slices.Clone(r.leaves), func(p peer) bool { return p == nil }))) {
				r.t.Fatalf("epoch %d: members %v", r.epoch, got)
			}
			if s.Epoch() != r.epoch {
				r.t.Fatalf("epoch %d, want %d", s.Epoch(), r.epoch)
			}
		}
		r.must(p.sendKey(), "send key")
		for _, q := range r.members {
			if q != p {
				r.must(p.receiveKey(q.user()), "receive key")
			}
		}
	}
	for _, from := range r.members {
		for codec, frames := range r.frames {
			frame := frames[rand.N(len(frames))]
			sealed, err := from.encrypt(codec, frame)
			r.must(err, "encrypt")
			for _, to := range r.members {
				if to == from {
					continue
				}
				got, err := to.decrypt(from.user(), codec, sealed)
				r.must(err, fmt.Sprintf("decrypt codec %d", codec))
				if want := sent(codec, frame); !bytes.Equal(got, want) {
					r.t.Fatalf("epoch %d: codec %d: got %x, want %x", r.epoch, codec, got, want)
				}
			}
		}
	}
}

// sent returns the frame as receivers see it.
func sent(codec Codec, frame []byte) []byte { return splitFrame(codec, frame).frame }

func testFrames() map[Codec][][]byte {
	random := rand.New(rand.NewPCG(1, 2))
	noise := func(n int, prefix ...byte) []byte {
		b := slices.Clone(prefix)
		for range n {
			b = append(b, byte(random.Uint32()))
		}
		return b
	}
	short, long := []byte{0, 0, 1}, []byte{0, 0, 0, 1}
	obu := func(header, n int) []byte { return append([]byte{byte(header), byte(n)}, noise(n)...) }
	return map[Codec][][]byte{
		CodecOpus: {noise(1, 0x78), noise(160, 0x78), noise(maxAudioFrame-1, 0x78)},
		CodecVP8:  {noise(900, 0x10), noise(300, 0x11), noise(3, 0x10)},
		CodecVP9:  {noise(700, 0x82)},
		CodecH264: {
			slices.Concat(long, noise(12, 0x67, 0x42), short, noise(4, 0x68), short, noise(3000, 0x65, 0x88, 0x84)),
			slices.Concat(long, noise(500, 0x41, 0x9a, 0x24)),
			slices.Concat(short, noise(500, 0x41, 0x9a), long, noise(500, 0x41, 0x12)),
			noise(64, 7),
		},
		CodecH265: {
			slices.Concat(long, noise(20, 0x40, 0x01), long, noise(40, 0x42, 0x01), short, noise(9, 0x44, 0x01), short, noise(2000, 0x26, 0x01)),
			slices.Concat(long, noise(400, 0x02, 0x01)),
		},
		CodecAV1: {
			slices.Concat([]byte{0x12, 0x00}, obu(0x0a, 11), obu(0x32, 120)),
			slices.Concat([]byte{0x12, 0x00}, obu(0x32, 100), obu(0x32, 90)),
			slices.Concat([]byte{0x36, 0x20, 100}, noise(100)),
			noise(80, 0x30),
		},
	}
}
