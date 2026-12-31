package dave

import "testing"

func testKey(seed int) []byte {
	b := make([]byte, 2017)
	for i := range b {
		b[i] = byte(i*seed + i>>8)
	}
	return b
}

// The codes come from the functions that the Fluxer app shows them with.
func TestCodesMatchApp(t *testing.T) {
	for _, tt := range []struct {
		keyA  int
		userA uint64
		keyB  int
		userB uint64
		want  string
	}{
		{3, 123456789012345678, 5, 234567890123456789, "50486 42430 85772 29459 93951 60264 16501 88046 82950"},
		{7, 18446744073709551615, 7, 1, "97222 29385 58882 67642 10083 00453 78768 23681 96267"},
	} {
		for range 2 {
			got, err := verificationCode(testKey(tt.keyA), tt.userA, testKey(tt.keyB), tt.userB)
			if err != nil || got != tt.want {
				t.Errorf("verification code %q, want %q, %v", got, tt.want, err)
			}
			tt.keyA, tt.userA, tt.keyB, tt.userB = tt.keyB, tt.userB, tt.keyA, tt.userA
		}
	}
	b := make([]byte, 48)
	for i := range b {
		b[i] = byte(255 - 5*i)
	}
	if got, want := displayCode(b, privacyDigits), "82475 24850 67225 09600 51975 94350"; got != want {
		t.Errorf("privacy code %q, want %q", got, want)
	}
}

func TestVerificationCode(t *testing.T) {
	p := goPeers(t, 0, 2)
	a, b := p[0].(*goPeer), p[1].(*goPeer)
	if _, err := a.VerificationCode("1001:go-1"); err != ErrNoGroup {
		t.Fatalf("without a group: %v", err)
	}
	newRoom(t).bootstrap(p, 0)
	want, err := a.VerificationCode("1001:go-1")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := b.VerificationCode("1000:go-0"); err != nil || got != want {
		t.Fatalf("codes %q and %q, %v", got, want, err)
	}
	if _, err := a.VerificationCode("1001:go-2"); err != ErrUnknownMember {
		t.Fatalf("unknown member: %v", err)
	}
}
