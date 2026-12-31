package dave

import (
	"bytes"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/invaliduser231/fluxer-go/voice/dave/internal/mls"
)

func testRatchet(b byte) *KeyRatchet {
	return &KeyRatchet{secret: bytes.Repeat([]byte{b}, mls.SecretSize)}
}

func pair(b byte) (*Encryptor, *Decryptor) {
	e, d := NewEncryptor(), NewDecryptor()
	e.SetKey(testRatchet(b))
	d.SetKey(testRatchet(b))
	return e, d
}

func seal(t testing.TB, e *Encryptor, codec Codec, frame []byte) []byte {
	t.Helper()
	out, err := e.Encrypt(codec, frame)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRefusedFrames(t *testing.T) {
	e, d := pair(1)
	for name, tt := range map[string]struct {
		codec Codec
		frame []byte
	}{
		"empty":            {CodecOpus, nil},
		"no codec":         {0, []byte{1}},
		"unknown codec":    {7, []byte{1}},
		"long audio":       {CodecOpus, make([]byte, maxAudioFrame+1)},
		"long video":       {CodecVP8, make([]byte, maxVideoFrame+1)},
		"only ignored av1": {CodecAV1, []byte{0x12, 0x00}},
	} {
		if _, err := e.Encrypt(tt.codec, tt.frame); err != ErrFrame {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := NewEncryptor().Encrypt(CodecOpus, []byte{1}); err != ErrNoKey {
		t.Errorf("encrypt without key: %v", err)
	}
	sealed := seal(t, e, CodecOpus, []byte("frame"))
	if _, err := NewDecryptor().Decrypt(CodecOpus, sealed); err != ErrNoKey {
		t.Errorf("decrypt without key: %v", err)
	}
	for _, plain := range [][]byte{nil, []byte("frame"), bytes.Repeat([]byte{marker}, 40)} {
		if _, err := d.Decrypt(CodecOpus, plain); err != ErrNotEncrypted {
			t.Errorf("plain frame of %d bytes: %v", len(plain), err)
		}
	}
	for i := range sealed {
		damaged := bytes.Clone(sealed)
		damaged[i] ^= 1
		if out, err := d.Decrypt(CodecOpus, damaged); err == nil || out != nil {
			t.Errorf("a frame damaged at %d was accepted", i)
		}
	}
	if _, err := d.Decrypt(CodecOpus, sealed); err != nil {
		t.Errorf("good frame after damaged ones: %v", err)
	}
	if _, err := d.Decrypt(CodecOpus, sealed); err != ErrReplay {
		t.Errorf("repeated frame: %v", err)
	}
}

func TestTrailer(t *testing.T) {
	// The body has 10 bytes, the tag is zero.
	frame := func(data ...byte) []byte {
		b := append(make([]byte, 10+tagSize), data...)
		return append(b, byte(trailerSize+len(data)), marker, marker)
	}
	for name, tt := range map[string]struct {
		frame []byte
		ok    bool
	}{
		"no ranges":         {frame(5), true},
		"largest nonce":     {frame(0xff, 0xff, 0xff, 0xff, 0x0f), true},
		"two ranges":        {frame(5, 0, 2, 3, 7), true},
		"no nonce":          {frame(), false},
		"open nonce":        {frame(0x80), false},
		"padded nonce":      {frame(0x85, 0), false},
		"nonce of 33 bits":  {frame(0xff, 0xff, 0xff, 0xff, 0x1f), false},
		"range without end": {frame(5, 0), false},
		"empty range":       {frame(5, 0, 0), false},
		"padded offset":     {frame(5, 0x80, 0, 2), false},
		"range past body":   {frame(5, 3, 8), false},
		"overlap":           {frame(5, 0, 4, 3, 2), false},
		"adjacent":          {frame(5, 0, 3, 3, 2), false},
		"descending":        {frame(5, 5, 2, 0, 2), false},
		"empty body":        {frame(5)[10:], false},
		"size too small":    {append(make([]byte, 30), trailerSize-1, marker, marker), false},
		"size too large":    {append(make([]byte, 300), trailerSize+maxTrailerData+1, marker, marker), false},
		"size past start":   {append(make([]byte, 20), 60, marker, marker), false},
	} {
		if _, ok := parseTrailer(tt.frame); ok != tt.ok {
			t.Errorf("%s: %v", name, ok)
		}
	}
}

func TestSilencePassesUnencrypted(t *testing.T) {
	d := NewDecryptor()
	if got, err := d.Decrypt(CodecOpus, opusSilence); err != nil || !bytes.Equal(got, opusSilence) {
		t.Errorf("silence: %x, %v", got, err)
	}
	if _, err := d.Decrypt(CodecVP8, opusSilence); err != ErrNotEncrypted {
		t.Errorf("silence as video: %v", err)
	}
	e, d := pair(1)
	if got, err := d.Decrypt(CodecOpus, seal(t, e, CodecOpus, opusSilence)); err != nil || !bytes.Equal(got, opusSilence) {
		t.Errorf("encrypted silence: %x, %v", got, err)
	}
}

// A depacketizer writes a size into the last OBU, which is not part of the encrypted
// frame.
func TestAV1SizeOfLastOBU(t *testing.T) {
	e, d := pair(1)
	payload := bytes.Repeat([]byte{0x55}, 200)
	frame := slices.Concat([]byte{0x0a, 2, 1, 2}, []byte{0x32, 0xc8, 0x01}, payload)
	bare := slices.Concat([]byte{0x0a, 2, 1, 2}, []byte{0x30}, payload)
	sealed := seal(t, e, CodecAV1, frame)
	if got, err := d.Decrypt(CodecAV1, sealed); err != nil || !bytes.Equal(got, bare) {
		t.Errorf("got %x, want %x, %v", got, bare, err)
	}
	sealed = withLastSize(seal(t, e, CodecAV1, frame))
	if got, err := d.Decrypt(CodecAV1, sealed); err != nil || !bytes.Equal(got, frame) {
		t.Errorf("with size: got %x, want %x, %v", got, frame, err)
	}
}

func TestClearRanges(t *testing.T) {
	for name, tt := range map[string]struct {
		codec  Codec
		frame  []byte
		ranges []span
	}{
		"opus":          {CodecOpus, make([]byte, 20), nil},
		"vp9":           {CodecVP9, make([]byte, 20), nil},
		"vp8 key frame": {CodecVP8, make([]byte, 20), []span{{0, 10}}},
		"vp8 delta":     {CodecVP8, append([]byte{1}, make([]byte, 19)...), []span{{0, 1}}},
		"short vp8 key": {CodecVP8, make([]byte, 9), nil},
		"h264":          {CodecH264, []byte{0, 0, 1, 0x67, 9, 9, 0, 0, 1, 0x65, 0xb8, 5, 5, 5}, []span{{0, 13}}},
		// 31 zero bits around an emulation prevention byte, then the 31 bits of the value.
		"h264 long value": {
			CodecH264,
			[]byte{0, 0, 0, 1, 0x65, 0, 0, 3, 0, 1, 0xff, 0xff, 0xff, 0xff, 0xc0, 5, 5},
			[]span{{0, 15}},
		},
		"h264 no units":  {CodecH264, []byte{1, 2, 3, 4, 5}, nil},
		"h265 parameter": {CodecH265, []byte{0, 0, 1, 0x40, 1, 9, 9}, []span{{0, 8}}},
		"h265 slice":     {CodecH265, []byte{0, 0, 1, 0x26, 1, 9, 9}, []span{{0, 6}}},
		"av1":            {CodecAV1, []byte{0x12, 0, 0x0a, 1, 7, 0x36, 1, 2, 8, 8}, []span{{0, 2}, {3, 2}}},
	} {
		if got := splitFrame(tt.codec, tt.frame).ranges; !slices.Equal(got, tt.ranges) {
			t.Errorf("%s: %v, want %v", name, got, tt.ranges)
		}
	}
}

// Large frames sometimes encrypt to bytes with a start code. They take another nonce.
func TestNoStartCodesInCiphertext(t *testing.T) {
	const frames = 40
	for _, codec := range []Codec{CodecH264, CodecH265} {
		e, _ := pair(1)
		for range frames {
			if out := seal(t, e, codec, largeFrame(codec)); startsUnit(out, splitFrame(codec, largeFrame(codec)).ranges) {
				t.Errorf("codec %d: start code in the ciphertext", codec)
			}
		}
		if e.key.sent.Load() == frames {
			t.Errorf("codec %d: no frame had to be encrypted again", codec)
		}
	}
}

func largeFrame(codec Codec) []byte {
	header := []byte{0, 0, 0, 1, 0x26, 0x01, 0x9a, 0x24}
	if codec == CodecH264 {
		header[4] = 0x41
	}
	return append(header, bytes.Repeat([]byte{0xa5}, 1<<20)...)
}

func TestKeyTransition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		old, d := pair(1)
		late, tooLate := seal(t, old, CodecOpus, []byte("late")), seal(t, old, CodecOpus, []byte("too late"))
		e := NewEncryptor()
		e.SetKey(testRatchet(2))
		d.SetKey(testRatchet(2))
		first := seal(t, e, CodecOpus, []byte("new"))
		if _, err := d.Decrypt(CodecOpus, first); err != nil {
			t.Errorf("new key: %v", err)
		}
		time.Sleep(keyTransition)
		if _, err := d.Decrypt(CodecOpus, late); err != nil {
			t.Errorf("old key in the window: %v", err)
		}
		time.Sleep(time.Millisecond)
		if _, err := d.Decrypt(CodecOpus, tooLate); err != ErrDecrypt {
			t.Errorf("old key after the window: %v", err)
		}
		d.SetKey(testRatchet(2))
		if _, err := d.Decrypt(CodecOpus, first); err != ErrReplay {
			t.Errorf("setting the same key forgot the nonces: %v", err)
		}
		d.SetKey(nil)
		time.Sleep(keyTransition + time.Millisecond)
		if _, err := d.Decrypt(CodecOpus, seal(t, e, CodecOpus, []byte("x"))); err != ErrNoKey {
			t.Errorf("after the last key: %v", err)
		}
	})
}

func TestGenerations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, d := pair(1)
		e.key.sent.Store(1<<generationShift - 2)
		var sealed [][]byte
		for range 6 {
			sealed = append(sealed, seal(t, e, CodecOpus, []byte("frame")))
		}
		open := func(i int, want error) {
			t.Helper()
			if _, err := d.Decrypt(CodecOpus, sealed[i]); err != want {
				t.Errorf("frame %d: %v, want %v", i, err, want)
			}
		}
		open(0, nil)
		open(2, ErrDecrypt)
		time.Sleep((1<<generationShift/maxFramesPerSec + 1) * time.Second)
		open(2, nil)
		open(2, ErrReplay)
		time.Sleep(generationExpiry)
		open(1, nil)
		time.Sleep(time.Millisecond)
		open(1, ErrReplay)
		open(3, nil)
		open(5, nil)
		open(4, nil)

		e.key.sent.Store(maxSendGenerations<<generationShift - 1)
		seal(t, e, CodecOpus, []byte("last"))
		if _, err := e.Encrypt(CodecOpus, []byte("more")); err != ErrKeyUsedUp {
			t.Errorf("used up key: %v", err)
		}
	})
}

// Encryptors for audio and video share the nonces of the key, and setting the same key
// again does not start over.
func TestNoncesAreNeverRepeated(t *testing.T) {
	a, _, _ := session(t)
	nonces := map[uint32]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			e := NewEncryptor()
			for i := range 200 {
				if i%50 == 0 {
					key, err := a.SenderKey(a.user())
					if err != nil {
						t.Error(err)
						return
					}
					e.SetKey(key)
				}
				out, err := e.Encrypt(CodecOpus, []byte("frame"))
				if err != nil {
					t.Error(err)
					return
				}
				trailer, _ := parseTrailer(out)
				mu.Lock()
				if nonces[trailer.nonce] {
					t.Errorf("nonce %d repeated", trailer.nonce)
				}
				nonces[trailer.nonce] = true
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if len(nonces) != 800 {
		t.Errorf("%d nonces", len(nonces))
	}
}

func FuzzDecrypt(f *testing.F) {
	e, _ := pair(1)
	for codec, frames := range testFrames() {
		for _, frame := range frames {
			f.Add(uint8(codec), seal(f, e, codec, frame))
		}
	}
	f.Fuzz(func(t *testing.T, codec uint8, frame []byte) {
		input := bytes.Clone(frame)
		_, d := pair(1)
		out, err := d.Decrypt(Codec(codec), frame)
		if (out == nil) != (err != nil) {
			t.Errorf("%x, %v", out, err)
		}
		if !bytes.Equal(input, frame) {
			t.Error("the input changed")
		}
	})
}

func FuzzEncrypt(f *testing.F) {
	for codec, frames := range testFrames() {
		for _, frame := range frames {
			f.Add(uint8(codec), frame)
		}
	}
	f.Fuzz(func(t *testing.T, codec uint8, frame []byte) {
		e, d := pair(1)
		input := bytes.Clone(frame)
		sealed, err := e.Encrypt(Codec(codec), frame)
		if !bytes.Equal(input, frame) {
			t.Error("the input changed")
		}
		if err != nil {
			if !errors.Is(err, ErrFrame) {
				t.Error(err)
			}
			return
		}
		got, err := d.Decrypt(Codec(codec), sealed)
		if err != nil || !bytes.Equal(got, sent(Codec(codec), frame)) {
			t.Errorf("got %x, want %x, %v", got, sent(Codec(codec), frame), err)
		}
	})
}

func BenchmarkEncryptOpus(b *testing.B) {
	e, _ := pair(1)
	frame := make([]byte, 160)
	b.ReportAllocs()
	for b.Loop() {
		e.Encrypt(CodecOpus, frame)
	}
}

func BenchmarkDecryptOpus(b *testing.B) {
	e, _ := pair(1)
	sealed := seal(b, e, CodecOpus, make([]byte, 160))
	d := NewDecryptor()
	d.SetKey(testRatchet(1))
	b.ReportAllocs()
	for b.Loop() {
		d.keys[0].seen = false
		if _, err := d.Decrypt(CodecOpus, sealed); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEncryptH264(b *testing.B) {
	e, _ := pair(1)
	frame := testFrames()[CodecH264][0]
	b.SetBytes(int64(len(frame)))
	b.ReportAllocs()
	for b.Loop() {
		e.Encrypt(CodecH264, frame)
	}
}
