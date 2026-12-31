package dave

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"

	"golang.org/x/crypto/scrypt"
)

const (
	fingerprintVersion = 1
	privacyDigits      = 30
	verificationDigits = 45
	groupDigits        = 5
)

var fingerprintSalt = []byte{
	0x24, 0xca, 0xb1, 0x7a, 0x7a, 0xf8, 0xec, 0x2b, 0x82, 0xb4, 0x12, 0xb9, 0x2d, 0xab, 0x19, 0x2e,
}

// PrivacyCode returns the code that all members of the current epoch share: 30 digits in
// groups of five.
func (s *Session) PrivacyCode() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	group, err := s.group()
	if err != nil {
		return "", err
	}
	return displayCode(group.Authenticator(), privacyDigits), nil
}

// VerificationCode returns the code that the local user and the member with the given
// identity share: 45 digits in groups of five. It only depends on the two users and their
// identity keys. The derivation takes some 50 ms.
func (s *Session) VerificationCode(identity string) (string, error) {
	account, err := accountID(identity)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	if !s.established {
		s.mu.Unlock()
		return "", ErrNoGroup
	}
	remote := s.member(UserID(identity))
	s.mu.Unlock()
	if remote == nil {
		return "", ErrUnknownMember
	}
	return verificationCode(s.key.PublicKey(), s.account, remote.SignatureKey(), account)
}

func verificationCode(keyA []byte, userA uint64, keyB []byte, userB uint64) (string, error) {
	a, b := fingerprint(keyA, userA), fingerprint(keyB, userB)
	if bytes.Compare(a, b) > 0 {
		a, b = b, a
	}
	sum, err := scrypt.Key(append(a, b...), fingerprintSalt, 1<<14, 8, 2, 64)
	if err != nil {
		return "", err
	}
	return displayCode(sum, verificationDigits), nil
}

func fingerprint(key []byte, user uint64) []byte {
	b := binary.BigEndian.AppendUint16(nil, fingerprintVersion)
	b = append(b, key...)
	return binary.BigEndian.AppendUint64(b, user)
}

func displayCode(b []byte, digits int) string {
	var groups []string
	for i := 0; i < digits; i += groupDigits {
		var v uint64
		for _, x := range b[i : i+groupDigits] {
			v = v<<8 | uint64(x)
		}
		groups = append(groups, fmt.Sprintf("%05d", v%100_000))
	}
	return strings.Join(groups, " ")
}
