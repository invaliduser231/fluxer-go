package dave

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strconv"
	"testing"

	"github.com/invaliduser231/fluxer-go/voice/dave/internal/mls"
)

const vectorFile = "testdata/libdave.json"

// vectors is a call in which all other members run libdave, as seen by one session.
type vectors struct {
	UserID, ConnectionID  string
	SigningKey, Sender    []byte
	KeyPackage, Init, Key []byte
	Steps                 []*vectorStep
}

type vectorStep struct {
	Proposals [][]byte `json:",omitempty"`
	Commit    []byte   `json:",omitempty"`
	Welcome   []byte   `json:",omitempty"`
	Code      string
	Secrets   map[uint64][]byte
	Frames    []vectorFrame `json:",omitempty"`
}

type vectorFrame struct {
	User          uint64
	Codec         Codec
	Sealed, Plain []byte
}

func TestVectors(t *testing.T) {
	b, err := os.ReadFile(vectorFile)
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	key, err := ParseSigningKey(v.SigningKey)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSession(Config{GroupID: testGroup, UserID: v.UserID, ConnectionID: v.ConnectionID, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetExternalSender(v.Sender); err != nil {
		t.Fatal(err)
	}
	if s.join, err = mls.LoadKeyPackage(v.KeyPackage, v.Init, v.Key, key.key); err != nil {
		t.Fatal(err)
	}
	anyone := func(uint64) bool { return true }
	decryptors := map[uint64]*Decryptor{}
	codecs := map[Codec]bool{}
	for i, step := range v.Steps {
		for _, p := range step.Proposals {
			if _, err := s.ProcessProposals(p, anyone); err != nil {
				t.Fatalf("step %d: proposals: %v", i, err)
			}
		}
		if step.Welcome != nil {
			err = s.ProcessWelcome(step.Welcome, anyone)
		} else {
			err = s.ProcessCommit(step.Commit)
		}
		if err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		if code, err := s.PrivacyCode(); err != nil || code != step.Code {
			t.Fatalf("step %d: privacy code %q, want %q, %v", i, code, step.Code, err)
		}
		if len(s.Members()) != len(step.Secrets) {
			t.Fatalf("step %d: %d members, want %d", i, len(s.Members()), len(step.Secrets))
		}
		for user, want := range step.Secrets {
			key, err := s.SenderKey(user)
			if err != nil || !bytes.Equal(key.secret, want) {
				t.Fatalf("step %d: wrong media key of %d, %v", i, user, err)
			}
			if decryptors[user] == nil {
				decryptors[user] = NewDecryptor()
			}
			decryptors[user].SetKey(key)
		}
		for _, f := range step.Frames {
			got, err := decryptors[f.User].Decrypt(f.Codec, f.Sealed)
			if err != nil || !bytes.Equal(got, f.Plain) {
				t.Fatalf("step %d: codec %d: got %x, want %x, %v", i, f.Codec, got, f.Plain, err)
			}
			codecs[f.Codec] = true
		}
	}
	if len(v.Steps) < 5 || len(codecs) != 6 {
		t.Errorf("only %d steps and %d codecs", len(v.Steps), len(codecs))
	}
}

// recorder notes what the server sends to a session.
type recorder struct {
	*goPeer
	v    vectors
	step *vectorStep
}

func (r *recorder) keyPackage() ([]byte, error) {
	k, err := r.goPeer.keyPackage()
	if err != nil {
		return nil, err
	}
	r.v.KeyPackage = k
	r.v.Init, r.v.Key, err = r.join.Private()
	return k, err
}

func (r *recorder) proposals(payload []byte, known []uint64) ([]byte, error) {
	r.step.Proposals = append(r.step.Proposals, payload)
	return r.goPeer.proposals(payload, known)
}

func (r *recorder) commit(commit []byte) error {
	r.step.Commit = commit
	return r.goPeer.commit(commit)
}

func (r *recorder) welcome(welcome []byte, known []uint64) error {
	r.step.Welcome = welcome
	return r.goPeer.welcome(welcome, known)
}

// finish adds what libdave says about the epoch.
func (r *recorder) finish(t *testing.T, lib []*libPeer, frames bool) {
	t.Helper()
	var err error
	if r.step.Code, err = lib[0].code(); err != nil {
		t.Fatal(err)
	}
	r.step.Secrets = map[uint64][]byte{}
	for _, m := range r.Members() {
		if r.step.Secrets[m.UserID], err = lib[0].secret(m.UserID); err != nil {
			t.Fatal(err)
		}
	}
	samples := testFrames()
	for _, codec := range slices.Sorted(maps.Keys(samples)) {
		if !frames {
			break
		}
		for _, frame := range samples[codec] {
			if len(frame) > 1000 {
				continue
			}
			f := vectorFrame{User: lib[1].id, Codec: codec}
			if f.Sealed, err = lib[1].encrypt(codec, frame); err != nil {
				t.Fatal(err)
			}
			if f.Plain, err = lib[0].decrypt(lib[1].id, codec, f.Sealed); err != nil {
				t.Fatal(err)
			}
			r.step.Frames = append(r.step.Frames, f)
		}
	}
	r.v.Steps = append(r.v.Steps, r.step)
	r.step = &vectorStep{}
}

// TestRecordVectors writes new vectors when DAVE_RECORD is set too.
func TestRecordVectors(t *testing.T) {
	if os.Getenv("DAVE_RECORD") == "" {
		t.Skip("DAVE_RECORD is not set")
	}
	l := startLibdave(t)
	r := newRoom(t)
	member := newGoPeer(t, 0)
	rec := &recorder{goPeer: member, step: &vectorStep{}, v: vectors{
		UserID: strconv.Itoa(1000), ConnectionID: "go-0", SigningKey: member.key.Bytes(), Sender: r.server.ExternalSender(),
	}}
	var lib []*libPeer
	var p []peer
	for i := range 5 {
		lib = append(lib, newLibPeer(t, l, i))
		p = append(p, lib[i])
	}
	r.bootstrap([]peer{p[0], rec, p[1]}, 0)
	rec.step.Proposals = nil
	rec.finish(t, lib, true)
	r.transition(nil, nil, 2)
	rec.finish(t, lib, false)
	r.transition(p[2:4], nil, 0)
	rec.finish(t, lib, false)
	r.transition(p[4:5], p[2:3], 2)
	rec.finish(t, lib, false)
	r.transition(nil, p[3:4], 0)
	rec.finish(t, lib, true)
	b, err := json.Marshal(rec.v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(vectorFile, append(b, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}
