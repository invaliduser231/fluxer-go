package dave

import (
	"strings"
	"testing"
)

func TestIdentity(t *testing.T) {
	for _, tt := range []struct {
		user, connection string
		ok               bool
	}{
		{"123456789012345678", "amber-otter-k3x9", true},
		{"18446744073709551615", strings.Repeat("z", 32), true},
		{"", "a", false},
		{"0", "a", false},
		{"012", "a", false},
		{"+12", "a", false},
		{"18446744073709551616", "a", false},
		{"1:2", "a", false},
		{"1", "", false},
		{"1", "Amber", false},
		{"1", "a:b", false},
		{"1", strings.Repeat("z", 33), false},
	} {
		got, err := Identity(tt.user, tt.connection)
		if (err == nil) != tt.ok {
			t.Errorf("Identity(%q, %q): %v", tt.user, tt.connection, err)
		}
		if tt.ok && got != tt.user+":"+tt.connection {
			t.Errorf("Identity(%q, %q) = %q", tt.user, tt.connection, got)
		}
	}
}

// The values come from hash() of CPython with PYTHONHASHSEED=0, which is SipHash-1-3
// with a zero key.
func TestSipHash(t *testing.T) {
	for in, want := range map[string]uint64{
		"a":                                   0x407448d2b89b1813,
		"1234567":                             0xa33d651594fdae81,
		"12345678":                            0x3489982430560a87,
		"123456789012345678:amber-otter-k3x9": 0x9875053255fe424d,
		"18446744073709551615:" + strings.Repeat("z", 32): 0x5c622959bbe8ed04,
	} {
		if got := sipHash13(0, 0, []byte(in)); got != want {
			t.Errorf("sipHash13(%q) = %#x, want %#x", in, got, want)
		}
	}
	if a, b := UserID("1:a"), UserID("1:b"); a == b || a&1 == 0 || b&1 == 0 {
		t.Errorf("user IDs %d and %d", a, b)
	}
}
