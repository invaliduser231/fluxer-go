package dave

import (
	"errors"

	"github.com/invaliduser231/fluxer-go/voice/dave/internal/mls"
)

// ProtocolVersion is the DAVE protocol version this package implements.
const ProtocolVersion = 2

// Codec names the codec of a media frame. It decides which bytes of the frame stay
// unencrypted.
type Codec uint8

// Codecs that DAVE can carry.
const (
	CodecOpus Codec = iota + 1
	CodecVP8
	CodecVP9
	CodecH264
	CodecH265
	CodecAV1
)

// Errors of Session.
var (
	// ErrMalformed is returned when a message cannot be parsed.
	ErrMalformed = mls.ErrMalformed
	// ErrInvalid is returned when a message breaks a rule of MLS or DAVE, for example
	// with a wrong signature or a commit for another proposal set.
	ErrInvalid = mls.ErrInvalid
	// ErrRemoved is returned for a commit that removes the local member.
	ErrRemoved = mls.ErrRemoved
	// ErrTooLarge is returned when a message exceeds the limits of the protocol. The
	// ratchet tree of some 600 members no longer fits a welcome.
	ErrTooLarge = errors.New("dave: message too large")
	// ErrNoGroup is returned when the call needs a group that does not exist yet.
	ErrNoGroup = errors.New("dave: no group")
	// ErrHasGroup is returned for a welcome when the session already has a group.
	ErrHasGroup = errors.New("dave: already in a group")
	// ErrNoExternalSender is returned when the external sender package has not arrived.
	ErrNoExternalSender = errors.New("dave: no external sender")
	// ErrExternalSender is returned when an external sender differs from the pinned one.
	ErrExternalSender = errors.New("dave: external sender changed")
	// ErrEpoch is returned when an epoch does not follow the current one.
	ErrEpoch = errors.New("dave: epoch out of order")
	// ErrUnknownMember is returned when a proposal or welcome names a member that the
	// caller does not know, or when a user ID is not in the group.
	ErrUnknownMember = errors.New("dave: unknown member")
)

// Errors of Encryptor and Decryptor.
var (
	// ErrNoKey is returned when no media key is set.
	ErrNoKey = errors.New("dave: no media key")
	// ErrFrame is returned when a frame cannot be encrypted: it is empty, too large or
	// needs too many unencrypted ranges.
	ErrFrame = errors.New("dave: unsupported frame")
	// ErrKeyUsedUp is returned when a media key has encrypted its maximum of frames.
	ErrKeyUsedUp = errors.New("dave: media key used up")
	// ErrNotEncrypted is returned when a frame has no valid DAVE trailer.
	ErrNotEncrypted = errors.New("dave: frame is not encrypted")
	// ErrReplay is returned when the nonce of a frame was already used or is too old.
	ErrReplay = errors.New("dave: replayed frame")
	// ErrDecrypt is returned when no key decrypts a frame.
	ErrDecrypt = errors.New("dave: frame does not decrypt")
)
