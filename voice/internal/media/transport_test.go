package media

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

func TestDialChecksTheCertificate(t *testing.T) {
	r := newRelay(t, nil)
	roots := x509.NewCertPool()
	roots.AddCert(r.cert)
	wrong := strings.Repeat("ab", 32)
	for name, tc := range map[string]struct {
		auth  Auth
		name  string
		roots *x509.CertPool
		ok    bool
	}{
		"hash":                       {auth: Auth{AuthCertificateHash, []string{r.hash}}, ok: true},
		"second hash":                {auth: Auth{AuthCertificateHash, []string{wrong, r.hash}}, ok: true},
		"wrong hash":                 {auth: Auth{AuthCertificateHash, []string{wrong}}},
		"wrong hash, trusted root":   {auth: Auth{AuthCertificateHash, []string{wrong}}, roots: roots},
		"no hash":                    {auth: Auth{Mode: AuthCertificateHash}},
		"malformed hash":             {auth: Auth{AuthCertificateHash, []string{r.hash[1:]}}},
		"trusted root":               {auth: Auth{Mode: AuthWebPKI}, roots: roots, ok: true},
		"untrusted root":             {auth: Auth{Mode: AuthWebPKI}},
		"untrusted root, right hash": {auth: Auth{AuthWebPKI, []string{r.hash}}},
		"other name":                 {auth: Auth{Mode: AuthWebPKI}, roots: roots, name: "other.test"},
		"unknown mode":               {auth: Auth{Mode: "none"}, roots: roots},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cfg := r.config()
			cfg.Auth, cfg.roots = tc.auth, tc.roots
			if tc.name != "" {
				cfg.ServerName = tc.name
			}
			tr, err := Dial(t.Context(), cfg)
			if tr != nil {
				_ = tr.Close(CloseLeave, "")
			}
			if (err == nil) != tc.ok {
				t.Fatalf("got error %v, want success %t", err, tc.ok)
			}
		})
	}
}

func TestDialRefusesABadServer(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*tls.Config, *quic.Config)
		answer []byte
	}{
		"no datagrams":            {change: func(_ *tls.Config, c *quic.Config) { c.EnableDatagrams = false }},
		"other protocol":          {change: func(c *tls.Config, _ *quic.Config) { c.NextProtos = []string{"h3"} }},
		"missing capability":      {answer: serverSetup(capKeyframeStream | capAudioRED)},
		"capability not offered":  {answer: serverSetup(capsOffered | 1<<9)},
		"not a server setup":      {answer: keyframeMessage(5)},
		"trailing bytes":          {answer: frameControl([]byte{controlServerSetup, 62, 0})},
		"control frame too large": {answer: []byte{0x7F, 0xFF, controlServerSetup, 62}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRelay(t, tc.change)
			if tc.answer != nil {
				r.reply(tc.answer)
			}
			if tr, err := Dial(t.Context(), r.config()); err == nil {
				_ = tr.Close(CloseLeave, "")
				t.Fatal("the transport opened")
			}
		})
	}
}

func TestDialSendsTheSetup(t *testing.T) {
	r := newRelay(t, nil)
	cfg := r.config()
	cfg.Token = bytes.Repeat([]byte{7}, tokenLen)
	want := append([]byte{controlClientSetup, 62, tokenLen}, cfg.Token...)
	early := cfg
	early.Early = &Early{Token: strings.Repeat("t", 70)}
	early.Early.Binding[0] = 9
	wantEarly := append([]byte{controlEarlySetup, 62}, early.Early.Binding[:]...)
	wantEarly = append(append(wantEarly, 0x40, 70), early.Early.Token...)
	for i, c := range []TransportConfig{cfg, early} {
		tr, err := Dial(t.Context(), c)
		if err != nil {
			t.Fatal(err)
		}
		_ = tr.Close(CloseLeave, "")
		r.mu.Lock()
		got := r.setups[i]
		r.mu.Unlock()
		if !bytes.Equal(got, [][]byte{want, wantEarly}[i]) {
			t.Fatalf("setup %d: got %x", i, got)
		}
	}
	cfg.Token = cfg.Token[1:]
	if _, err := Dial(t.Context(), cfg); err == nil {
		t.Fatal("accepted a short connect token")
	}
}

func TestDialGivesUpOnASilentServer(t *testing.T) {
	r := newRelay(t, nil)
	r.reply(nil)
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := Dial(ctx, r.config()); err == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("got %v after %v", err, time.Since(start))
	}
}

func TestDialHasADeadline(t *testing.T) {
	t.Parallel()
	r := newRelay(t, nil)
	r.reply(nil)
	start := time.Now()
	_, err := Dial(context.Background(), r.config())
	if d := time.Since(start); err == nil || d < setupTimeout-100*time.Millisecond || d > setupTimeout+time.Second {
		t.Fatalf("got %v after %v", err, d)
	}
}

func TestDialIPv6(t *testing.T) {
	r, err := listenRelay(t, "[::1]:0", nil)
	if err != nil {
		t.Skipf("no IPv6: %v", err)
	}
	cfg := r.config()
	cfg.Host = "::1"
	tr, err := Dial(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	_ = tr.Close(CloseLeave, "")
}

func TestDialReportsTheReasonOfTheServer(t *testing.T) {
	r := newRelay(t, nil)
	r.reply(nil)
	go func() {
		conn := <-r.accepted(1)
		_ = conn.CloseWithError(2, "unknown connect token")
	}()
	_, err := Dial(t.Context(), r.config())
	var closed *CloseError
	if !errors.As(err, &closed) || !closed.Remote || closed.Code != 2 || closed.Reason != "unknown connect token" {
		t.Fatalf("got %v", err)
	}
}

func TestTransportReportsWhyItEnded(t *testing.T) {
	for name, tc := range map[string]struct {
		end    func(*relayConn, *Transport)
		remote bool
		code   uint64
	}{
		"server close":   {func(c *relayConn, _ *Transport) { _ = c.conn.CloseWithError(7, "media circuit breaker") }, true, 7},
		"client close":   {func(_ *relayConn, t *Transport) { _ = t.Close(CloseLeave, "bye") }, false, CloseLeave},
		"control ended":  {func(c *relayConn, _ *Transport) { _ = c.control.Close() }, false, CloseControlEnded},
		"second setup":   {func(c *relayConn, _ *Transport) { _, _ = c.control.Write(serverSetup(62)) }, false, CloseProtocolViolation},
		"control broken": {func(c *relayConn, _ *Transport) { _, _ = c.control.Write([]byte{0}) }, false, CloseProtocolViolation},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRelay(t, nil)
			tr := r.dial()
			if tr.Err() != nil {
				t.Fatal("an open transport has an error")
			}
			tc.end(r.client(0), tr)
			select {
			case <-tr.Done():
			case <-time.After(5 * time.Second):
				t.Fatal("the transport is still open")
			}
			var closed *CloseError
			if !errors.As(tr.Err(), &closed) || closed.Remote != tc.remote || closed.Code != tc.code {
				t.Fatalf("got %+v", tr.Err())
			}
		})
	}
}

func TestDialAnyFallsBack(t *testing.T) {
	addrs := []netip.AddrPort{netip.MustParseAddrPort("[::1]:1"), netip.MustParseAddrPort("127.0.0.1:1"), netip.MustParseAddrPort("127.0.0.2:1")}
	var order []netip.AddrPort
	failed := errors.New("refused")
	_, err := dialAny(t.Context(), addrs, func(_ context.Context, a netip.AddrPort) (*quic.Conn, error) {
		order = append(order, a)
		return nil, failed
	})
	if !errors.Is(err, failed) || len(order) != 3 || order[0] != addrs[0] || order[2] != addrs[2] {
		t.Fatalf("got %v after %v", err, order)
	}
}

func (r *relay) accepted(n int) <-chan *quic.Conn {
	out := make(chan *quic.Conn, 1)
	go func() {
		for {
			r.mu.Lock()
			if len(r.setups) >= n && len(r.pending) >= n {
				out <- r.pending[n-1]
				r.mu.Unlock()
				return
			}
			r.mu.Unlock()
			time.Sleep(time.Millisecond)
		}
	}()
	return out
}
