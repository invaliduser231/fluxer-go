package dave

import (
	"encoding/binary"
	"errors"
	"math/bits"
	"strconv"
	"strings"
)

const maxConnectionID = 32

var errIdentity = errors.New("dave: invalid member identity")

// Identity returns the DAVE member identity "<user>:<connection>". The user ID is a
// decimal number and the connection ID has 1 to 32 characters of a-z, 0-9 and "-".
func Identity(userID, connectionID string) (string, error) {
	identity := userID + ":" + connectionID
	_, err := accountID(identity)
	return identity, err
}

func accountID(identity string) (uint64, error) {
	user, connection, _ := strings.Cut(identity, ":")
	id, err := strconv.ParseUint(user, 10, 64)
	if err != nil || id == 0 || strconv.FormatUint(id, 10) != user {
		return 0, errIdentity
	}
	if connection == "" || len(connection) > maxConnectionID || strings.Trim(connection, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
		return 0, errIdentity
	}
	return id, nil
}

// UserID returns the numeric DAVE user ID of a member identity. It is SipHash-1-3 of
// the identity with the low bit set.
func UserID(identity string) uint64 {
	return sipHash13(0x9E3779B97F4A7C15, 0xC2B2AE3D27D4EB4F, []byte(identity)) | 1
}

func sipHash13(k0, k1 uint64, b []byte) uint64 {
	v0, v1 := k0^0x736f6d6570736575, k1^0x646f72616e646f6d
	v2, v3 := k0^0x6c7967656e657261, k1^0x7465646279746573
	round := func() {
		v0 += v1
		v2 += v3
		v1 = bits.RotateLeft64(v1, 13) ^ v0
		v3 = bits.RotateLeft64(v3, 16) ^ v2
		v0 = bits.RotateLeft64(v0, 32)
		v2 += v1
		v0 += v3
		v1 = bits.RotateLeft64(v1, 17) ^ v2
		v3 = bits.RotateLeft64(v3, 21) ^ v0
		v2 = bits.RotateLeft64(v2, 32)
	}
	block := func(m uint64) {
		v3 ^= m
		round()
		v0 ^= m
	}
	last := uint64(len(b)) << 56
	for ; len(b) >= 8; b = b[8:] {
		block(binary.LittleEndian.Uint64(b))
	}
	var tail [8]byte
	copy(tail[:], b)
	block(last | binary.LittleEndian.Uint64(tail[:]))
	v2 ^= 0xff
	round()
	round()
	round()
	return v0 ^ v1 ^ v2 ^ v3
}
