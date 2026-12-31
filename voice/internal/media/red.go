package media

import "errors"

const (
	redOffset      = 960
	redBlockLenMax = 1023
)

var errRED = errors.New("media: malformed audio redundancy")

func redLen(primary, previous []byte) int {
	if previous == nil {
		return 1 + len(primary)
	}
	return 5 + len(previous) + len(primary)
}

func appendRED(b []byte, payloadType uint8, primary, previous []byte) []byte {
	if previous != nil {
		n := len(previous)
		b = append(b, 0x80|payloadType, redOffset>>6, redOffset&0x3F<<2|uint8(n>>8), uint8(n))
	}
	b = append(b, payloadType)
	b = append(b, previous...)
	return append(b, primary...)
}

// splitRED returns the frame of the packet and the repeated previous frame, if there is one.
func splitRED(b []byte) (primary, previous []byte, err error) {
	if len(b) < 2 {
		return nil, nil, errRED
	}
	if b[0]&0x80 == 0 {
		return b[1:], nil, nil
	}
	if len(b) < 6 {
		return nil, nil, errRED
	}
	offset, n := int(b[1])<<6|int(b[2]>>2), int(b[2]&3)<<8|int(b[3])
	if offset != redOffset || n == 0 || b[4]&0x80 != 0 || b[4] != b[0]&0x7F || len(b) <= 5+n {
		return nil, nil, errRED
	}
	return b[5+n:], b[5 : 5+n], nil
}
