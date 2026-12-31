package mls

import "math/bits"

// Nodes are numbered as in RFC 9420 appendix C. Trees are always full, so no bounds are
// needed below the root.

func level(x uint32) int { return bits.TrailingZeros32(^x) }

func left(x uint32) uint32 { return x ^ 1<<(level(x)-1) }

func right(x uint32) uint32 { return x ^ 3<<(level(x)-1) }

func parent(x uint32) uint32 {
	k := level(x)
	return (x | 1<<k) &^ (1 << (k + 1))
}

func sibling(x uint32) uint32 {
	p := parent(x)
	if x < p {
		return right(p)
	}
	return left(p)
}

func below(x, ancestor uint32) bool {
	span := uint32(1)<<level(ancestor) - 1
	return x+span >= ancestor && x <= ancestor+span
}
