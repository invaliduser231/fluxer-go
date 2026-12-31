// Package davetest has the server side of DAVE for tests: the external sender of a group
// and the framing of its payloads.
package davetest

import (
	"encoding/binary"

	"github.com/invaliduser231/fluxer-go/voice/dave/internal/mls"
)

// Server is the external sender of one group.
type Server struct {
	group  []byte
	sender *mls.ExternalSender
}

// NewServer returns a server for the group with the given media_session_id.
func NewServer(groupID uint64) (*Server, error) {
	sender, err := mls.NewExternalSender()
	if err != nil {
		return nil, err
	}
	return &Server{binary.BigEndian.AppendUint64(nil, groupID), sender}, nil
}

// ExternalSender returns the payload of op 25.
func (s *Server) ExternalSender() []byte { return s.sender.Package() }

// Proposal is one signed proposal.
type Proposal []byte

// Add proposes to add the member of a key package from op 26.
func (s *Server) Add(epoch uint64, keyPackage []byte) (Proposal, error) {
	return s.sender.Add(s.group, epoch, keyPackage)
}

// Remove proposes to remove the member at a leaf. Members take the leftmost free leaf,
// the creator of the group has leaf 0.
func (s *Server) Remove(epoch uint64, leaf uint32) (Proposal, error) {
	return s.sender.Remove(s.group, epoch, leaf)
}

// Append returns the payload of op 27 that adds proposals to the set.
func Append(proposals ...Proposal) []byte {
	messages := make([][]byte, len(proposals))
	for i, p := range proposals {
		messages[i] = p
	}
	return mls.EncodeProposals(messages...)
}

// Revoke returns the payload of op 27 that takes proposals out of the set.
func Revoke(proposals ...Proposal) ([]byte, error) {
	refs := make([][]byte, len(proposals))
	for i, p := range proposals {
		ref, err := mls.MessageRef(p)
		if err != nil {
			return nil, err
		}
		refs[i] = ref
	}
	return mls.EncodeRevoke(refs...), nil
}

// Split splits the payload of op 28 into the commit for op 29 and the welcome, which is
// nil when the commit adds nobody.
func Split(payload []byte) (commit, welcome []byte, err error) { return mls.SplitCommit(payload) }

// WelcomeFor returns the welcome of op 30 for the member of a key package.
func WelcomeFor(welcome, keyPackage []byte) ([]byte, error) {
	return mls.WelcomeFor(welcome, keyPackage)
}
