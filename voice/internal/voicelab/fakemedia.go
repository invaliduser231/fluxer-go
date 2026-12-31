package voicelab

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/hex"
	"io"
	"math/big"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/quicvarint"
)

// fakeMedia forwards datagrams, keyframe streams and keyframe requests between the members of a
// room.
type fakeMedia struct {
	f    *fake
	hash string
	port int

	mu     sync.Mutex
	tokens map[string]*fakeSession
}

type fakePeer struct {
	conn    *quic.Conn
	control *quic.Stream
}

func newFakeMedia(t testing.TB, f *fake) *fakeMedia {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "voice.test"}, DNSNames: []string{"voice.test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	l, err := quic.ListenAddr("127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, NextProtos: []string{"flx-voice-1"},
	}, &quic.Config{EnableDatagrams: true, MaxIncomingUniStreams: 64})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	sum := sha256.Sum256(der)
	m := &fakeMedia{f: f, hash: hex.EncodeToString(sum[:]), port: l.Addr().(*net.UDPAddr).Port, tokens: map[string]*fakeSession{}}
	go func() {
		for {
			conn, err := l.Accept(context.Background())
			if err != nil {
				return
			}
			go m.serve(conn)
		}
	}()
	return m
}

func (m *fakeMedia) expect(s *fakeSession) []byte {
	token := make([]byte, 32)
	_, _ = rand.Read(token)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tokens[string(token)] = s
	return token
}

func control(body []byte) []byte { return append(quicvarint.Append(nil, uint64(len(body))), body...) }

func readControl(r *bufio.Reader) ([]byte, error) {
	n, err := quicvarint.Read(r)
	if err != nil {
		return nil, err
	}
	body := make([]byte, n)
	_, err = io.ReadFull(r, body)
	return body, err
}

func (p *fakePeer) requestKeyframe(ssrc uint32) {
	if p != nil {
		_, _ = p.control.Write(control(binary.BigEndian.AppendUint32([]byte{3}, ssrc)))
	}
}

func (m *fakeMedia) serve(conn *quic.Conn) {
	stream, err := conn.AcceptStream(conn.Context())
	if err != nil {
		return
	}
	in := bufio.NewReader(stream)
	setup, err := readControl(in)
	if err != nil || len(setup) < 32 {
		return
	}
	m.mu.Lock()
	s := m.tokens[string(setup[len(setup)-32:])]
	m.mu.Unlock()
	if s == nil {
		_ = conn.CloseWithError(2, "unknown connect token")
		return
	}
	m.f.mu.Lock()
	s.media = &fakePeer{conn, stream}
	m.f.mu.Unlock()
	_, _ = stream.Write(control(quicvarint.Append([]byte{5}, 14)))
	go m.datagrams(s, conn)
	go m.streams(s, conn)
	for {
		body, err := readControl(in)
		if err != nil {
			return
		}
		if len(body) == 5 && body[0] == 3 {
			ssrc := binary.BigEndian.Uint32(body[1:])
			for _, o := range m.receivers(s, 0) {
				o.requestKeyframe(ssrc)
			}
		}
	}
}

// receivers returns the members that get what s sends on ssrc. Video goes only to those who want it.
func (m *fakeMedia) receivers(s *fakeSession, ssrc uint32) []*fakePeer {
	m.f.mu.Lock()
	defer m.f.mu.Unlock()
	var out []*fakePeer
	for _, o := range s.room.others(s) {
		if o.media != nil && (ssrc == 0 || ssrc == s.ssrc || o.wants[ssrc]) {
			out = append(out, o.media)
		}
	}
	return out
}

func (m *fakeMedia) datagrams(s *fakeSession, conn *quic.Conn) {
	for {
		b, err := conn.ReceiveDatagram(conn.Context())
		if err != nil {
			return
		}
		var ssrc uint32
		if b[0] != 2 && len(b) >= 13 {
			ssrc = binary.BigEndian.Uint32(b[9:])
		}
		for _, o := range m.receivers(s, ssrc) {
			_ = o.conn.SendDatagram(b)
		}
	}
}

func (m *fakeMedia) streams(s *fakeSession, conn *quic.Conn) {
	for {
		in, err := conn.AcceptUniStream(conn.Context())
		if err != nil {
			return
		}
		go func() {
			b, err := io.ReadAll(in)
			if err != nil || len(b) < 5 {
				return
			}
			for _, o := range m.receivers(s, binary.BigEndian.Uint32(b[1:])) {
				if out, err := o.conn.OpenUniStream(); err == nil {
					_, _ = out.Write(b)
					_ = out.Close()
				}
			}
		}()
	}
}
