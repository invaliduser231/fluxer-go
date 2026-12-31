package dave

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/invaliduser231/fluxer-go/voice/dave/internal/mls"
)

const (
	maxSenderSize  = 262_144
	maxInputSize   = 1_048_576
	maxCommitSize  = 4_194_303
	maxWelcomeSize = 4_194_303

	mediaLabel = "Fluxer DAVE v2 Secure Frames"
)

// Config describes the local member of a group.
type Config struct {
	// GroupID is the media_session_id of the Session Description.
	GroupID uint64
	// UserID is the ID of the local user.
	UserID string
	// ConnectionID is the voice connection ID of the local user.
	ConnectionID string
	// Key is the identity key. When nil, the session generates one.
	Key *SigningKey
}

// Member is one member of the established group.
type Member struct {
	// UserID is the numeric DAVE user ID.
	UserID uint64
	// SignatureKey is the encoded public identity key.
	SignatureKey []byte
}

// Session is the local member of the MLS group of a call. It is safe for concurrent
// use.
type Session struct {
	mu        sync.Mutex
	id        []byte
	account   uint64
	user      uint64
	key       *SigningKey
	senderPkg []byte
	sender    *mls.Sender

	leaf *mls.OwnLeaf
	join *mls.OwnKeyPackage
	// base is the state that proposals apply to: the established group, or the group
	// that the member creates for epoch 1.
	base        *mls.Group
	established bool
	proposals   []*mls.Proposal
	pending     *mls.Pending
	keys        map[uint64]*KeyRatchet
}

// NewSession returns a session without a group.
func NewSession(cfg Config) (*Session, error) {
	identity := cfg.UserID + ":" + cfg.ConnectionID
	account, err := accountID(identity)
	if err != nil {
		return nil, err
	}
	if cfg.GroupID == 0 {
		return nil, errors.New("dave: no group ID")
	}
	key := cfg.Key
	if key == nil {
		if key, err = NewSigningKey(); err != nil {
			return nil, err
		}
	}
	return &Session{
		id:      binary.BigEndian.AppendUint64(nil, cfg.GroupID),
		account: account,
		user:    UserID(identity),
		key:     key,
	}, nil
}

// SetExternalSender takes the payload of op 25 and pins it. A different package later
// returns ErrExternalSender.
func (s *Session) SetExternalSender(pkg []byte) error {
	if len(pkg) > maxSenderSize {
		return ErrTooLarge
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sender != nil {
		if !bytes.Equal(pkg, s.senderPkg) {
			return ErrExternalSender
		}
		return nil
	}
	pkg = bytes.Clone(pkg)
	sender, err := mls.ParseSender(pkg)
	if err != nil {
		return err
	}
	s.senderPkg, s.sender = pkg, sender
	return nil
}

func (s *Session) ownLeaf() (*mls.OwnLeaf, error) {
	if s.leaf == nil {
		leaf, err := mls.NewOwnLeaf(s.user, s.key.key)
		if err != nil {
			return nil, err
		}
		s.leaf = leaf
	}
	return s.leaf, nil
}

// KeyPackage returns a new key package for op 26. Only the latest one can be used to
// join.
func (s *Session) KeyPackage() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	leaf, err := s.ownLeaf()
	if err != nil {
		return nil, err
	}
	join, err := leaf.KeyPackage()
	if err != nil {
		return nil, err
	}
	s.join = join
	return join.Bytes(), nil
}

// PrepareEpoch handles op 24. Epoch 1 leaves the current group and creates a new one. A
// key package from before the call stays valid if the session had no group and no
// proposals. For a later epoch it only checks the order. Call it once for each transition
// ID, because it drops the proposals of epoch 1.
func (s *Session) PrepareEpoch(epoch uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if epoch != 1 {
		if epoch == 0 || s.established && epoch != s.base.Epoch()+1 {
			return ErrEpoch
		}
		return nil
	}
	if s.sender == nil {
		return ErrNoExternalSender
	}
	if s.established || len(s.proposals) > 0 || s.pending != nil {
		s.reset()
	}
	leaf, err := s.ownLeaf()
	if err != nil {
		return err
	}
	s.base = mls.NewGroup(s.id, leaf, s.sender)
	return nil
}

// ProcessProposals takes the payload of op 27 and returns the payload of op 28, or nil
// when the local member has nothing to commit because the proposals remove it. A payload
// that does not change the proposal set returns the same commit again. known reports
// whether a DAVE user ID may join; it must not call the session. After an error the
// proposal set is unchanged.
func (s *Session) ProcessProposals(payload []byte, known func(userID uint64) bool) ([]byte, error) {
	if len(payload) > maxInputSize {
		return nil, ErrTooLarge
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.base == nil {
		return nil, ErrNoGroup
	}
	update, err := mls.ParseUpdate(bytes.Clone(payload))
	if err != nil {
		return nil, err
	}
	proposals, err := s.updated(update, known)
	if err != nil {
		return nil, err
	}
	if s.pending == nil || len(proposals) != len(s.proposals) {
		pending, err := s.base.Commit(proposals)
		if err != nil && !errors.Is(err, ErrRemoved) {
			return nil, err
		}
		if pending != nil && len(pending.Commit)+len(pending.Welcome) > maxCommitSize {
			return nil, ErrTooLarge
		}
		s.pending, s.proposals = pending, proposals
	}
	if s.pending == nil {
		return nil, nil
	}
	return slices.Concat(s.pending.Commit, s.pending.Welcome), nil
}

// updated returns the proposal set after an update. An update only adds or only
// revokes, so sets of equal length are equal.
func (s *Session) updated(u *mls.Update, known func(uint64) bool) ([]*mls.Proposal, error) {
	out := slices.Clone(s.proposals)
	index := func(ref []byte) int {
		return slices.IndexFunc(out, func(p *mls.Proposal) bool { return bytes.Equal(p.Ref(), ref) })
	}
	if u.Revoke {
		for _, ref := range u.Refs {
			i := index(ref)
			if i < 0 {
				return nil, fmt.Errorf("%w: revoked proposal is unknown", ErrInvalid)
			}
			out = slices.Delete(out, i, i+1)
		}
		return out, nil
	}
	added, err := s.base.Proposals(u)
	if err != nil {
		return nil, err
	}
	for _, p := range added {
		if user, ok := p.Added(); ok && (known == nil || !known(user)) {
			return nil, fmt.Errorf("%w: %d", ErrUnknownMember, user)
		}
		if index(p.Ref()) < 0 {
			out = append(out, p)
		}
	}
	return out, nil
}

// ProcessCommit applies the commit of op 29, without the transition ID.
func (s *Session) ProcessCommit(commit []byte) error {
	if len(commit) > maxCommitSize {
		return ErrTooLarge
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.base == nil {
		return ErrNoGroup
	}
	if s.pending != nil && bytes.Equal(commit, s.pending.Commit) {
		s.enter(s.pending.Group)
		return nil
	}
	group, err := s.base.Apply(bytes.Clone(commit), s.proposals)
	if err != nil {
		return err
	}
	s.enter(group)
	return nil
}

// ProcessWelcome joins the group with the welcome of op 30, without the transition ID.
// known reports whether a DAVE user ID may be in the group; it must not call the
// session.
func (s *Session) ProcessWelcome(welcome []byte, known func(userID uint64) bool) error {
	if len(welcome) > maxWelcomeSize {
		return ErrTooLarge
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.established:
		return ErrHasGroup
	case s.sender == nil:
		return ErrNoExternalSender
	case s.join == nil:
		return fmt.Errorf("%w: welcome without key package", ErrInvalid)
	}
	group, err := mls.Join(bytes.Clone(welcome), s.join, s.id, s.sender)
	if err != nil {
		return err
	}
	for _, m := range group.Members() {
		if user := m.UserID(); user != s.user && (known == nil || !known(user)) {
			return fmt.Errorf("%w: %d", ErrUnknownMember, user)
		}
	}
	s.enter(group)
	return nil
}

func (s *Session) enter(group *mls.Group) {
	s.reset()
	s.base, s.established, s.keys = group, true, map[uint64]*KeyRatchet{}
}

func (s *Session) reset() {
	s.leaf, s.join, s.base, s.established = nil, nil, nil, false
	s.proposals, s.pending, s.keys = nil, nil, nil
}

// Reset leaves the group and drops all key packages. The external sender stays pinned.
func (s *Session) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reset()
	return nil
}

func (s *Session) group() (*mls.Group, error) {
	if !s.established {
		return nil, ErrNoGroup
	}
	return s.base, nil
}

// Epoch returns the epoch of the established group, or 0 without one.
func (s *Session) Epoch() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.established {
		return 0
	}
	return s.base.Epoch()
}

// UserID returns the numeric DAVE user ID of the local member.
func (s *Session) UserID() uint64 { return s.user }

// PublicKey returns the encoded public identity key of the local member.
func (s *Session) PublicKey() []byte { return s.key.PublicKey() }

// Members returns the members of the established group.
func (s *Session) Members() []Member {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.established {
		return nil
	}
	var out []Member
	for _, m := range s.base.Members() {
		out = append(out, Member{m.UserID(), m.SignatureKey()})
	}
	return out
}

// SenderKey returns the media key of a member in the current epoch. The local member
// uses it for an Encryptor, the others for a Decryptor.
func (s *Session) SenderKey(userID uint64) (*KeyRatchet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	group, err := s.group()
	if err != nil {
		return nil, err
	}
	if s.member(userID) == nil {
		return nil, ErrUnknownMember
	}
	if s.keys[userID] == nil {
		context := binary.LittleEndian.AppendUint64(nil, userID)
		s.keys[userID] = &KeyRatchet{secret: group.Export(mediaLabel, context, mls.SecretSize)}
	}
	return s.keys[userID], nil
}

func (s *Session) member(userID uint64) *mls.Leaf {
	for _, m := range s.base.Members() {
		if m.UserID() == userID {
			return m
		}
	}
	return nil
}

// String does not reveal the state of the session.
func (s *Session) String() string { return "dave.Session" }

// GoString does not reveal the state of the session.
func (s *Session) GoString() string { return s.String() }
