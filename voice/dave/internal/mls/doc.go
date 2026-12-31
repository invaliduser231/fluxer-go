// Package mls implements the parts of RFC 9420 that DAVE uses: a group member for the
// private cipher suite 0xF100, with basic credentials, PublicMessage framing and add
// and remove proposals from one external sender.
package mls

import "errors"

// Errors of this package. The dave package exports them.
var (
	ErrMalformed = errors.New("dave: malformed message")
	ErrInvalid   = errors.New("dave: invalid message")
	ErrRemoved   = errors.New("dave: removed from the group")
)
