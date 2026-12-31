package dave

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"testing"

	"github.com/invaliduser231/fluxer-go/voice/dave/internal/mls"
)

// libdave runs the WebAssembly build of libdave in Node. Set DAVE_WASM to the directory
// with libdave.js and libdave.wasm to run the interoperability tests.
type libdave struct {
	in  io.Writer
	out *bufio.Reader
}

type args map[string]any

func startLibdave(t testing.TB) *libdave {
	t.Helper()
	dir := os.Getenv("DAVE_WASM")
	if dir == "" {
		t.Skip("DAVE_WASM is not set")
	}
	cmd := exec.Command("node", "testdata/libdave.mjs", dir)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		in.Close()
		cmd.Wait()
	})
	return &libdave{in, bufio.NewReader(out)}
}

func (l *libdave) call(op string, a args) (string, error) {
	request := args{"op": op}
	for k, v := range a {
		if b, ok := v.([]byte); ok {
			v = base64.StdEncoding.EncodeToString(b)
		}
		request[k] = v
	}
	line, err := json.Marshal(request)
	if err != nil {
		return "", err
	}
	if _, err := l.in.Write(append(line, '\n')); err != nil {
		return "", err
	}
	line, err = l.out.ReadBytes('\n')
	if err != nil {
		return "", err
	}
	var reply struct {
		Value *string
		Error string
	}
	if err := json.Unmarshal(line, &reply); err != nil {
		return "", err
	}
	if reply.Error != "" {
		return "", fmt.Errorf("libdave %s: %s", op, reply.Error)
	}
	if reply.Value == nil {
		return "", nil
	}
	return *reply.Value, nil
}

var errRefused = errors.New("libdave refused")

func (l *libdave) bytes(op string, a args) ([]byte, error) {
	value, err := l.call(op, a)
	if err != nil {
		return nil, err
	}
	if value == "" {
		return nil, fmt.Errorf("%w: %s", errRefused, op)
	}
	return base64.StdEncoding.DecodeString(value)
}

func (l *libdave) apply(op string, a args) error {
	value, err := l.call(op, a)
	if err == nil && value != "applied" {
		err = fmt.Errorf("%w: %s %s", errRefused, op, value)
	}
	return err
}

type libPeer struct {
	*libdave
	name   string
	id     uint64
	key    *SigningKey
	public []byte
}

func newLibPeer(t testing.TB, l *libdave, n int) *libPeer {
	t.Helper()
	identity, err := Identity(strconv.Itoa(5000+n), fmt.Sprintf("lib-%d", n))
	if err != nil {
		t.Fatal(err)
	}
	key, err := NewSigningKey()
	if err != nil {
		t.Fatal(err)
	}
	return &libPeer{l, identity, UserID(identity), key, nil}
}

func decimals(users []uint64) []string {
	out := []string{}
	for _, u := range users {
		out = append(out, strconv.FormatUint(u, 10))
	}
	return out
}

func (p *libPeer) user() uint64 { return p.id }

func (p *libPeer) start(sender []byte) (err error) {
	p.public, err = p.bytes("join", args{
		"member": p.name, "group": strconv.FormatUint(testGroup, 10), "user": strconv.FormatUint(p.id, 10),
		"key": p.key.Bytes(), "sender": sender,
	})
	if err == nil && !bytes.Equal(p.public, p.key.PublicKey()) {
		err = errors.New("public keys differ")
	}
	return err
}

func (p *libPeer) keyPackage() ([]byte, error) { return p.bytes("keyPackage", args{"member": p.name}) }

func (p *libPeer) prepare(uint64) error { return nil }

func (p *libPeer) proposals(payload []byte, known []uint64) ([]byte, error) {
	return p.bytes("proposals", args{"member": p.name, "data": payload, "known": decimals(known)})
}

func (p *libPeer) commit(commit []byte) error {
	return p.apply("commit", args{"member": p.name, "data": commit})
}

func (p *libPeer) welcome(welcome []byte, known []uint64) error {
	return p.apply("welcome", args{"member": p.name, "data": welcome, "known": decimals(known)})
}

func (p *libPeer) code() (string, error) {
	b, err := p.bytes("authenticator", args{"member": p.name})
	if err != nil {
		return "", err
	}
	return displayCode(b, privacyDigits), nil
}

func (p *libPeer) secret(user uint64) ([]byte, error) {
	return p.bytes("secret", args{"member": p.name, "user": strconv.FormatUint(user, 10)})
}

func (p *libPeer) sendKey() error {
	secret, err := p.secret(p.id)
	if err != nil {
		return err
	}
	_, err = p.call("seal", args{"name": p.name, "secret": secret})
	return err
}

func (p *libPeer) from(user uint64) string { return fmt.Sprintf("%s<%d", p.name, user) }

func (p *libPeer) receiveKey(from uint64) error {
	secret, err := p.secret(from)
	if err != nil {
		return err
	}
	_, err = p.call("open", args{"name": p.from(from), "secret": secret})
	return err
}

func (p *libPeer) encrypt(codec Codec, frame []byte) ([]byte, error) {
	return p.bytes("encrypt", args{"name": p.name, "codec": codec, "data": frame})
}

func (p *libPeer) decrypt(from uint64, codec Codec, frame []byte) ([]byte, error) {
	return p.bytes("decrypt", args{"name": p.from(from), "codec": codec, "data": frame})
}

func mixedPeers(t testing.TB, l *libdave, n int) []peer {
	var out []peer
	for i := range n {
		if i%2 == 0 {
			out = append(out, newGoPeer(t, i))
		} else {
			out = append(out, newLibPeer(t, l, i))
		}
	}
	return out
}

func TestLibdaveRandomRooms(t *testing.T) {
	for range 4 {
		seed := rand.Uint64()
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			randomRoom(t, startLibdave(t), rand.New(rand.NewPCG(seed, 0)))
		})
	}
}

func randomRoom(t *testing.T, l *libdave, random *rand.Rand) {
	p := mixedPeers(t, l, 14)
	random.Shuffle(len(p), func(i, j int) { p[i], p[j] = p[j], p[i] })
	n := 2 + random.IntN(4)
	r := newRoom(t)
	r.bootstrap(p[:n], random.IntN(n))
	for range 14 {
		outside := slices.DeleteFunc(slices.Clone(p), func(q peer) bool { return slices.Contains(r.members, q) })
		add := outside[:random.IntN(min(len(outside), 4)+1)]
		inside := slices.Clone(r.members)
		random.Shuffle(len(inside), func(i, j int) { inside[i], inside[j] = inside[j], inside[i] })
		remove := inside[:random.IntN(min(len(inside)-1, 4))]
		r.transition(add, remove, random.IntN(len(inside)-len(remove)))
	}
}

// TestLibdaveFrames compares the encrypted bytes, not only the round trip.
func TestLibdaveFrames(t *testing.T) {
	t.Parallel()
	l := startLibdave(t)
	secret := testRatchet(1).secret
	if _, err := l.call("seal", args{"name": "frames", "secret": secret}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.call("open", args{"name": "frames", "secret": secret}); err != nil {
		t.Fatal(err)
	}
	encryptor, decryptor := NewEncryptor(), NewDecryptor()
	encryptor.SetKey(&KeyRatchet{secret: secret})
	decryptor.SetKey(&KeyRatchet{secret: secret})
	seed := rand.Uint64()
	t.Logf("seed %d", seed)
	random := rand.New(rand.NewPCG(seed, 0))
	const large = 40
	for i := range large {
		want, err := l.bytes("encrypt", args{"name": "frames", "codec": CodecH264, "data": largeFrame(CodecH264)})
		if err != nil {
			t.Fatal(err)
		}
		if got := seal(t, encryptor, CodecH264, largeFrame(CodecH264)); !bytes.Equal(got, want) {
			t.Fatalf("large frame %d differs", i)
		}
	}
	if encryptor.key.sent.Load() == large {
		t.Error("no large frame had to be encrypted again")
	}
	equal, whole, refused := map[Codec]int{}, map[Codec]int{}, map[Codec]int{}
	for range 6000 {
		codec := Codec(1 + random.IntN(6))
		frame := randomFrame(random, codec)
		if len(splitFrame(codec, frame).frame) == 0 {
			// libdave seals an AV1 frame of ignored OBUs into a frame that it refuses itself.
			continue
		}
		want, libErr := l.bytes("encrypt", args{"name": "frames", "codec": codec, "data": frame})
		got, err := encryptor.Encrypt(codec, frame)
		if (err == nil) != (libErr == nil) || !bytes.Equal(got, want) {
			t.Fatalf("codec %d frame %x:\n got %x %v\nwant %x %v", codec, frame, got, err, want, libErr)
		}
		if err != nil {
			refused[codec]++
			continue
		}
		equal[codec]++
		if t, ok := parseTrailer(got); ok && len(t.ranges) == 0 {
			whole[codec]++
		}
		plain, err := decryptor.Decrypt(codec, got)
		if err != nil {
			t.Fatal(err)
		}
		libPlain, err := l.bytes("decrypt", args{"name": "frames", "codec": codec, "data": got})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(plain, libPlain) {
			t.Fatalf("codec %d frame %x: decrypted %x, libdave %x", codec, frame, plain, libPlain)
		}
	}
	t.Logf("equal %v, of them without clear ranges %v, refused by both %v", equal, whole, refused)
	for codec := CodecOpus; codec <= CodecAV1; codec++ {
		if equal[codec] < 500 {
			t.Errorf("codec %d: only %d frames compared", codec, equal[codec])
		}
	}
	if refused[CodecH264] == 0 || whole[CodecH264] == 0 {
		t.Error("no H.264 frame reached the range limits")
	}
}

// randomFrame returns frames with many start codes, small NAL units and OBUs that are
// often malformed.
func randomFrame(random *rand.Rand, codec Codec) []byte {
	var b []byte
	noise := func(n int) {
		for range n {
			if random.IntN(3) == 0 {
				b = append(b, byte(random.IntN(4)))
			} else {
				b = append(b, byte(random.Uint32()))
			}
		}
	}
	switch codec {
	case CodecH264, CodecH265:
		kinds := []byte{0x65, 0x41, 0x67, 0x68, 0x06, 0x26, 0x02, 0x40, 0x42, 0x44}
		if random.IntN(4) == 0 {
			return slicedFrame(random, codec, 1+random.IntN(40))
		}
		for range 1 + random.IntN(12) {
			b = append(append(b, make([]byte, 2+random.IntN(2))...), 1)
			if random.IntN(12) > 0 {
				b = append(b, kinds[random.IntN(len(kinds))])
				noise(random.IntN(40))
			}
		}
	case CodecAV1:
		for range 1 + random.IntN(8) {
			header := byte(random.IntN(16)<<3 | random.IntN(8)&^1)
			if random.IntN(6) > 0 {
				header |= obuHasSize
			}
			b = append(b, header)
			if header&obuHasExtension != 0 {
				b = append(b, byte(random.Uint32()))
			}
			n := random.IntN(200)
			if header&obuHasSize != 0 {
				if n >= 0x80 {
					b = append(b, byte(n)|0x80, byte(n>>7))
				} else {
					b = append(b, byte(n))
				}
			}
			noise(n - random.IntN(20)/19)
		}
	default:
		noise(1 + random.IntN(200))
	}
	return b
}

// slicedFrame returns a valid frame that has a clear range for every slice.
func slicedFrame(random *rand.Rand, codec Codec, slices int) []byte {
	var b []byte
	for range slices {
		b = append(b, 0, 0, 0, 1, 0x02, 0x81)
		if codec == CodecH264 {
			b[len(b)-2] = 0x41
		}
		for range 8 + random.IntN(40) {
			b = append(b, byte(4+random.IntN(252)))
		}
	}
	return b
}

// TestLibdaveNonces compares which nonces are accepted: gaps, reordering, repeats and
// the next generation, which is too early for a new key.
func TestLibdaveNonces(t *testing.T) {
	t.Parallel()
	l := startLibdave(t)
	secret := bytes.Repeat([]byte{7}, mls.SecretSize)
	if _, err := l.call("open", args{"name": "nonces", "secret": secret}); err != nil {
		t.Fatal(err)
	}
	key := &KeyRatchet{secret: secret}
	encryptor, decryptor := NewEncryptor(), NewDecryptor()
	encryptor.SetKey(key)
	decryptor.SetKey(key)
	seed := rand.Uint64()
	t.Logf("seed %d", seed)
	random := rand.New(rand.NewPCG(seed, 0))
	accepted, refused, top := 0, 0, uint64(5000)
	for range 8000 {
		nonce := top - min(top, uint64(random.IntN(1500)))
		switch random.IntN(12) {
		case 0:
			nonce = top + uint64(random.IntN(1300))
		case 1:
			nonce = 1<<generationShift + uint64(random.IntN(10))
		case 2, 3, 4:
			nonce = top + 1
		}
		key.sent.Store(nonce)
		sealed, err := encryptor.Encrypt(CodecOpus, []byte("frame"))
		if err != nil {
			t.Fatal(err)
		}
		_, err = decryptor.Decrypt(CodecOpus, sealed)
		_, libErr := l.bytes("decrypt", args{"name": "nonces", "codec": CodecOpus, "data": sealed})
		if (err == nil) != (libErr == nil) {
			t.Fatalf("nonce %d after %d: %v, libdave %v", nonce, top, err, libErr)
		}
		if err != nil {
			refused++
			continue
		}
		accepted++
		top = max(top, nonce)
	}
	t.Logf("accepted %d, refused %d", accepted, refused)
	if accepted < 1000 || refused < 1000 {
		t.Error("the sequence is one-sided")
	}
}
