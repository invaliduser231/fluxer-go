package media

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
	"encoding/hex"
	"io"
	"math/big"
	mrand "math/rand/v2"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/quicvarint"
)

// relay is a media server for two clients. It passes everything one sends to the other, so the
// planes give feedback to each other, and it can damage the datagrams on the way.
type relay struct {
	t        testing.TB
	listener *quic.Listener
	cert     *x509.Certificate
	hash     string
	port     int

	mu      sync.Mutex
	answer  []byte // nil keeps the client waiting
	conns   []*relayConn
	setups  [][]byte
	pending []*quic.Conn
	damage  func(kind byte) (drop, duplicate bool, delay time.Duration)
	streams func() (drop bool, delay time.Duration)
	wg      sync.WaitGroup
}

type relayConn struct {
	conn    *quic.Conn
	control *quic.Stream
}

func certificate(t testing.TB) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "voice.test"}, DNSNames: []string{"voice.test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}

func serverSetup(caps uint64) []byte {
	return frameControl(quicvarint.Append([]byte{controlServerSetup}, caps))
}

func newRelay(t testing.TB, change func(*tls.Config, *quic.Config)) *relay {
	t.Helper()
	r, err := listenRelay(t, "127.0.0.1:0", change)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func listenRelay(t testing.TB, addr string, change func(*tls.Config, *quic.Config)) (*relay, error) {
	t.Helper()
	cert := certificate(t)
	tlsConf := &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{alpn}}
	conf := &quic.Config{EnableDatagrams: true, MaxIncomingUniStreams: 16}
	if change != nil {
		change(tlsConf, conf)
	}
	l, err := quic.ListenAddr(addr, tlsConf, conf)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(cert.Leaf.Raw)
	r := &relay{
		t: t, listener: l, cert: cert.Leaf, hash: hex.EncodeToString(sum[:]), port: l.Addr().(*net.UDPAddr).Port,
		answer: serverSetup(capsOffered),
	}
	r.wg.Go(func() {
		for {
			conn, err := l.Accept(context.Background())
			if err != nil {
				return
			}
			r.wg.Go(func() { r.serve(conn) })
		}
	})
	t.Cleanup(func() { _ = l.Close(); r.wg.Wait() })
	return r, nil
}

func (r *relay) reply(answer []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.answer = answer
}

func (r *relay) config() TransportConfig {
	return TransportConfig{
		Host: "127.0.0.1", ServerName: "voice.test", Port: r.port, Token: make([]byte, tokenLen),
		Auth: Auth{Mode: AuthCertificateHash, LeafSHA256: []string{r.hash}},
	}
}

func (r *relay) dial() *Transport {
	r.t.Helper()
	tr, err := Dial(r.t.Context(), r.config())
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = tr.Close(CloseLeave, "") })
	return tr
}

func (r *relay) other(c *relayConn) *relayConn {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, o := range r.conns {
		if o != c {
			return o
		}
	}
	return nil
}

func (r *relay) client(i int) *relayConn {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.conns[i]
}

func (r *relay) serve(conn *quic.Conn) {
	ctx := conn.Context()
	control, err := conn.AcceptStream(ctx)
	if err != nil {
		return
	}
	in := bufio.NewReader(control)
	setup, err := readControl(in)
	if err != nil {
		return
	}
	r.mu.Lock()
	r.setups = append(r.setups, setup)
	r.pending = append(r.pending, conn)
	answer := r.answer
	r.mu.Unlock()
	if answer == nil {
		<-ctx.Done()
		return
	}
	c := &relayConn{conn, control}
	r.mu.Lock()
	r.conns = append(r.conns, c)
	r.mu.Unlock()
	_, _ = control.Write(answer)
	r.wg.Go(func() { r.relayDatagrams(c) })
	r.wg.Go(func() { r.relayStreams(c) })
	for {
		body, err := readControl(in)
		if err != nil {
			return
		}
		if o := r.other(c); o != nil {
			_, _ = o.control.Write(frameControl(body))
		}
	}
}

func (r *relay) relayDatagrams(c *relayConn) {
	for {
		b, err := c.conn.ReceiveDatagram(c.conn.Context())
		if err != nil {
			return
		}
		o := r.other(c)
		if o == nil {
			continue
		}
		var drop, dup bool
		var delay time.Duration
		r.mu.Lock()
		if r.damage != nil {
			drop, dup, delay = r.damage(b[0])
		}
		r.mu.Unlock()
		if drop {
			continue
		}
		if delay > 0 {
			r.wg.Go(func() { time.Sleep(delay); _ = o.conn.SendDatagram(b) })
		} else {
			_ = o.conn.SendDatagram(b)
		}
		if dup {
			_ = o.conn.SendDatagram(b)
		}
	}
}

func (r *relay) relayStreams(c *relayConn) {
	for {
		s, err := c.conn.AcceptUniStream(c.conn.Context())
		if err != nil {
			return
		}
		r.wg.Go(func() {
			b, err := io.ReadAll(s)
			o := r.other(c)
			if err != nil || o == nil {
				return
			}
			r.mu.Lock()
			streams := r.streams
			r.mu.Unlock()
			if streams != nil {
				drop, delay := streams()
				if drop {
					return
				}
				time.Sleep(delay)
			}
			out, err := o.conn.OpenUniStream()
			if err != nil {
				return
			}
			_, _ = out.Write(b)
			_ = out.Close()
		})
	}
}

// lossy returns a repeatable damage function with the given percentages.
func lossy(seed uint64, drop, duplicate, reorder int) func(byte) (bool, bool, time.Duration) {
	rnd := mrand.New(mrand.NewPCG(seed, 1))
	return func(byte) (bool, bool, time.Duration) {
		var delay time.Duration
		if rnd.IntN(100) < reorder {
			delay = time.Duration(rnd.IntN(8)+1) * time.Millisecond
		}
		return rnd.IntN(100) < drop, rnd.IntN(100) < duplicate, delay
	}
}
