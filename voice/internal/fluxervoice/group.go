package fluxervoice

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/invaliduser231/fluxer-go/voice/dave"
	"github.com/invaliduser231/fluxer-go/voice/internal/media"
)

var daveCodecs = map[media.Codec]dave.Codec{
	media.Opus: dave.CodecOpus, media.VP8: dave.CodecVP8, media.VP9: dave.CodecVP9,
	media.H264: dave.CodecH264, media.H265: dave.CodecH265, media.AV1: dave.CodecAV1,
}

type transition struct {
	id       uint16
	proposed bool
	applied  bool
}

// group keeps the end-to-end encryption of a call in step with the voice server. The signalling
// goroutine drives it; Seal and Open run on media goroutines.
type group struct {
	c    *Conn
	self uint64
	enc  *dave.Encryptor

	sess       *dave.Session
	sender     []byte
	keyPackage []byte
	prepared   *transition
	joined     bool

	keyed atomic.Bool
	first chan struct{}
	once  sync.Once
	mu    sync.RWMutex
	dec   map[uint64]*dave.Decryptor
}

func newGroup(c *Conn) *group {
	return &group{c: c, enc: dave.NewEncryptor(), dec: map[uint64]*dave.Decryptor{}, first: make(chan struct{})}
}

func daveID(userID, connectionID string) uint64 {
	id, err := dave.Identity(userID, connectionID)
	if err != nil {
		return 0
	}
	return dave.UserID(id)
}

func (g *group) start(groupID uint64) error {
	g.self = daveID(g.c.cfg.UserID, g.c.cfg.ConnectionID)
	sess, err := dave.NewSession(dave.Config{
		GroupID: groupID, UserID: g.c.cfg.UserID, ConnectionID: g.c.cfg.ConnectionID, Key: g.c.cfg.Key,
	})
	if err != nil {
		return err
	}
	g.sess = sess
	if g.sender != nil {
		if err := sess.SetExternalSender(g.sender); err != nil {
			return err
		}
	}
	return g.offerKeyPackage(true)
}

func (g *group) offerKeyPackage(fresh bool) error {
	if fresh || g.keyPackage == nil {
		kp, err := g.sess.KeyPackage()
		if err != nil {
			return err
		}
		g.keyPackage = kp
	}
	g.c.send(outgoing{op: opKeyPackage, binary: g.keyPackage}, true)
	return nil
}

func (g *group) known(id uint64) bool { return id == g.self || g.c.roster.knows(id) }

func (g *group) handle(f frame) error {
	if f.op == opExternalSender {
		return g.setSender(f.binary)
	}
	if g.sess == nil {
		return nil
	}
	switch f.op {
	case opPrepareEpoch:
		var d struct {
			Transition uint16 `json:"transition_id"`
			Epoch      uint64 `json:"epoch"`
		}
		if err := json.Unmarshal(f.d, &d); err != nil {
			return err
		}
		return g.prepare(d.Transition, d.Epoch)
	case opProposals:
		return g.propose(f.binary)
	case opAnnounceCommit, opWelcome:
		if len(f.binary) < 3 {
			return errors.New("voice: short commit")
		}
		return g.enter(binary.BigEndian.Uint16(f.binary), f.binary[2:], f.op == opWelcome)
	case opExecuteTransition:
		var d struct {
			Transition uint16 `json:"transition_id"`
		}
		if err := json.Unmarshal(f.d, &d); err != nil {
			return err
		}
		return g.execute(d.Transition)
	}
	return nil
}

func (g *group) setSender(pkg []byte) error {
	if g.sess == nil {
		g.sender = append([]byte(nil), pkg...)
		return nil
	}
	return g.sess.SetExternalSender(pkg)
}

func (g *group) prepare(id uint16, epoch uint64) error {
	busy := g.prepared != nil && (g.prepared.proposed || g.prepared.applied)
	if epoch == 1 && (g.joined || busy) {
		if err := g.reset(); err != nil {
			return err
		}
	}
	g.prepared = &transition{id: id}
	if err := g.sess.PrepareEpoch(epoch); err != nil {
		return err
	}
	if g.joined {
		return nil
	}
	return g.offerKeyPackage(false)
}

func (g *group) reset() error {
	g.joined, g.keyPackage, g.prepared = false, nil, nil
	g.keyed.Store(false)
	g.enc.SetKey(nil)
	return g.sess.Reset()
}

func (g *group) propose(payload []byte) error {
	if g.prepared == nil || g.prepared.applied {
		return nil
	}
	out, err := g.sess.ProcessProposals(payload, g.known)
	if err != nil {
		return err
	}
	g.prepared.proposed = true
	if len(out) > 0 {
		g.c.send(outgoing{op: opCommitWelcome, binary: out}, true)
	}
	return nil
}

func (g *group) enter(id uint16, payload []byte, welcome bool) error {
	if g.prepared == nil || g.prepared.id != id || g.prepared.applied {
		return nil
	}
	var err error
	if welcome {
		err = g.sess.ProcessWelcome(payload, g.known)
	} else {
		err = g.sess.ProcessCommit(payload)
		if errors.Is(err, dave.ErrNoGroup) {
			return nil
		}
	}
	if err == nil {
		err = g.receiveKeys()
	}
	if err == nil && id == 0 {
		err = g.sendKey()
	}
	if err != nil {
		return errors.Join(err, g.recover(id))
	}
	g.joined, g.keyPackage, g.prepared.applied = true, nil, true
	g.c.refreshVideo()
	if id == 0 {
		g.prepared = nil
	} else {
		g.c.send(outgoing{op: opTransitionReady, d: map[string]any{"transition_id": id}}, true)
	}
	return nil
}

func (g *group) recover(id uint16) error {
	err := g.reset()
	g.c.send(outgoing{op: opInvalidCommit, d: map[string]any{"transition_id": id}}, true)
	return errors.Join(err, g.offerKeyPackage(true))
}

func (g *group) execute(id uint16) error {
	if g.prepared == nil || g.prepared.id != id || !g.prepared.applied {
		return nil
	}
	g.prepared = nil
	return g.sendKey()
}

func (g *group) receiveKeys() error {
	members := g.sess.Members()
	g.mu.Lock()
	defer g.mu.Unlock()
	current := make(map[uint64]*dave.Decryptor, len(members))
	for _, m := range members {
		if m.UserID == g.self {
			continue
		}
		key, err := g.sess.SenderKey(m.UserID)
		if err != nil {
			return err
		}
		d := g.dec[m.UserID]
		if d == nil {
			d = dave.NewDecryptor()
		}
		d.SetKey(key)
		current[m.UserID] = d
	}
	g.dec = current
	return nil
}

func (g *group) sendKey() error {
	key, err := g.sess.SenderKey(g.self)
	if err != nil {
		return err
	}
	g.enc.SetKey(key)
	g.keyed.Store(true)
	g.once.Do(func() { close(g.first) })
	g.c.events.Epoch()
	return nil
}

// Seal encrypts a frame of a local stream.
func (g *group) Seal(codec media.Codec, frame []byte) ([]byte, error) {
	return g.enc.Encrypt(daveCodecs[codec], frame)
}

// Open decrypts a frame of a remote stream.
func (g *group) Open(ssrc uint32, codec media.Codec, frame []byte) ([]byte, error) {
	g.mu.RLock()
	d := g.dec[g.c.roster.owner(ssrc)]
	g.mu.RUnlock()
	if d == nil {
		return nil, dave.ErrNoKey
	}
	return d.Decrypt(daveCodecs[codec], frame)
}
