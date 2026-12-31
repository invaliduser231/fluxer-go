package media

import (
	"bufio"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"
)

// Authentication modes of the media server certificate.
const (
	AuthWebPKI          = "web_pki"
	AuthCertificateHash = "certificate_hash"
)

// Application codes the client closes the transport with.
const (
	CloseLeave             = 0
	CloseProtocolViolation = 1
	CloseMediaUnreachable  = 2
	CloseControlEnded      = 3
	CloseTransportFailure  = 4
)

const (
	datagramLenMax = 1150
	datagramLenMin = 1024

	controlWriteTimeout = 5 * time.Second
)

// Auth tells how the certificate of the media server is checked.
type Auth struct {
	Mode       string
	LeafSHA256 []string
}

// Early authenticates a transport before Ready arrived.
type Early struct {
	Binding [32]byte
	Token   string
}

// TransportConfig describes the media transport of a Ready or a Voice Server Update.
type TransportConfig struct {
	Host string
	// ServerName is the TLS server name, Host when empty.
	ServerName string
	Port       int
	Auth       Auth
	// Token is the decoded connect token of Ready. It is unused when Early is set.
	Token []byte
	// Early opens the transport with the voice token. Dial then returns only after
	// the server saw an Identify with the same binding.
	Early *Early

	roots *x509.CertPool
}

func (cfg *TransportConfig) serverName() string {
	if cfg.ServerName != "" {
		return cfg.ServerName
	}
	return cfg.Host
}

// CloseError is the reason a transport ended.
type CloseError struct {
	// Remote is true when the server closed the transport. Both sides use the same
	// codes with different meanings.
	Remote bool
	Code   uint64
	Reason string
	Err    error
}

// Error implements error.
func (e *CloseError) Error() string {
	side := "client"
	if e.Remote {
		side = "server"
	}
	return fmt.Sprintf("media: %s closed the transport with %d: %s", side, e.Code, e.Reason)
}

// Unwrap returns the underlying connection error.
func (e *CloseError) Unwrap() error { return e.Err }

// Transport is a QUIC connection to a Fluxer voice server.
type Transport struct {
	conn        *quic.Conn
	control     *quic.Stream
	caps        uint64
	datagramMax atomic.Int64

	keyframes chan uint32
	requests  chan uint32
	done      chan struct{}
	wg        sync.WaitGroup

	mu    sync.Mutex
	local *CloseError
	err   error
}

// Dial opens the media transport and completes the setup exchange.
func Dial(ctx context.Context, cfg TransportConfig) (*Transport, error) {
	setup, err := setupMessage(&cfg)
	if err != nil {
		return nil, err
	}
	tlsConf, err := cfg.tls()
	if err != nil {
		return nil, err
	}
	handshake, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	addrs, err := resolve(handshake, cfg.Host, cfg.Port)
	if err != nil {
		return nil, fmt.Errorf("media: resolve %s: %w", cfg.Host, err)
	}
	conn, err := dialAny(handshake, addrs, func(ctx context.Context, addr netip.AddrPort) (*quic.Conn, error) {
		return quic.DialAddr(ctx, addr.String(), tlsConf.Clone(), quicConfig)
	})
	if err != nil {
		return nil, fmt.Errorf("media: connect to %s: %w", cfg.Host, err)
	}
	t := &Transport{
		conn: conn, keyframes: make(chan uint32, 32), requests: make(chan uint32, 32), done: make(chan struct{}),
	}
	if err := t.setup(ctx, setup); err != nil {
		var app *quic.ApplicationError
		if errors.As(err, &app) && app.Remote {
			err = closeError(err)
		}
		_ = conn.CloseWithError(CloseMediaUnreachable, "setup failed")
		<-conn.Context().Done()
		return nil, err
	}
	t.wg.Go(t.writeControl)
	go t.watch()
	return t, nil
}

func (t *Transport) setup(ctx context.Context, setup []byte) error {
	if proto := t.conn.ConnectionState().TLS.NegotiatedProtocol; proto != alpn {
		return fmt.Errorf("media: the server selected the protocol %q", proto)
	}
	if err := t.measure(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = t.conn.CloseWithError(CloseMediaUnreachable, "setup timed out") })
	defer stop()
	control, err := t.conn.OpenStreamSync(ctx)
	if err != nil {
		return err
	}
	t.control = control
	if _, err = control.Write(setup); err != nil {
		return errors.Join(context.Cause(ctx), err)
	}
	r := bufio.NewReader(control)
	body, err := readControl(r)
	if err != nil {
		return errors.Join(context.Cause(ctx), err)
	}
	if t.caps, err = parseServerSetup(body); err != nil {
		return err
	}
	if !stop() {
		return context.Cause(ctx)
	}
	t.wg.Go(func() { t.readControl(r) })
	return nil
}

// measure finds the datagram size the path supports. An oversized datagram is refused
// before anything is sent, and the error has the limit.
func (t *Transport) measure() error {
	var tooLarge *quic.DatagramTooLargeError
	if err := t.conn.SendDatagram(make([]byte, 1<<16)); !errors.As(err, &tooLarge) {
		return fmt.Errorf("media: the server does not support datagrams: %w", err)
	}
	if tooLarge.MaxDatagramPayloadSize < datagramLenMin {
		return fmt.Errorf("media: the path only supports datagrams of %d bytes", tooLarge.MaxDatagramPayloadSize)
	}
	t.datagramMax.Store(min(tooLarge.MaxDatagramPayloadSize, datagramLenMax))
	return nil
}

// streamFailed tells a reset stream from the end of the whole connection.
func streamFailed(err error) bool {
	var reset *quic.StreamError
	return errors.As(err, &reset)
}

func (t *Transport) readControl(r *bufio.Reader) {
	for {
		body, err := readControl(r)
		if err != nil {
			if errors.Is(err, errControl) {
				t.shut(CloseProtocolViolation, "malformed control message", err)
			} else if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || streamFailed(err) {
				t.shut(CloseControlEnded, "control stream closed", err)
			}
			return
		}
		if body[0] != controlKeyframe || len(body) != 5 {
			t.shut(CloseProtocolViolation, "unexpected control message", nil)
			return
		}
		select {
		case t.requests <- be32(body[1:]):
		default:
		}
	}
}

func (t *Transport) writeControl() {
	for {
		select {
		case ssrc := <-t.keyframes:
			_ = t.control.SetWriteDeadline(time.Now().Add(controlWriteTimeout))
			if _, err := t.control.Write(keyframeMessage(ssrc)); err != nil {
				if streamFailed(err) || errors.Is(err, os.ErrDeadlineExceeded) {
					t.shut(CloseControlEnded, "control stream failed", err)
				}
				return
			}
		case <-t.conn.Context().Done():
			return
		}
	}
}

func (t *Transport) requestKeyframe(ssrc uint32) bool {
	select {
	case t.keyframes <- ssrc:
		return true
	default:
		return false
	}
}

func (t *Transport) sendDatagram(b []byte) error {
	err := t.conn.SendDatagram(b)
	var tooLarge *quic.DatagramTooLargeError
	if errors.As(err, &tooLarge) {
		if tooLarge.MaxDatagramPayloadSize < datagramLenMin {
			t.shut(CloseTransportFailure, "datagram support lost", err)
			return err
		}
		t.datagramMax.Store(min(tooLarge.MaxDatagramPayloadSize, datagramLenMax))
	}
	return err
}

func (t *Transport) watch() {
	<-t.conn.Context().Done()
	err := context.Cause(t.conn.Context())
	t.mu.Lock()
	if t.local != nil {
		t.err = t.local
	} else {
		t.err = closeError(err)
	}
	t.mu.Unlock()
	t.wg.Wait()
	close(t.done)
}

func closeError(err error) *CloseError {
	var app *quic.ApplicationError
	if errors.As(err, &app) {
		return &CloseError{Remote: app.Remote, Code: uint64(app.ErrorCode), Reason: app.ErrorMessage, Err: err}
	}
	reason := "transport failed"
	var idle *quic.IdleTimeoutError
	if errors.As(err, &idle) {
		reason = "transport timed out"
	}
	return &CloseError{Code: CloseTransportFailure, Reason: reason, Err: err}
}

func (t *Transport) shut(code uint64, reason string, err error) {
	t.mu.Lock()
	if t.local == nil && t.conn.Context().Err() == nil {
		t.local = &CloseError{Code: code, Reason: reason, Err: err}
	}
	t.mu.Unlock()
	_ = t.conn.CloseWithError(quic.ApplicationErrorCode(code), reason)
}

// Close ends the transport with an application code and waits until it has ended.
func (t *Transport) Close(code uint64, reason string) error {
	t.shut(code, reason, nil)
	<-t.done
	return nil
}

// Done is closed when the transport has ended.
func (t *Transport) Done() <-chan struct{} { return t.done }

// Err returns the *CloseError of an ended transport, or nil.
func (t *Transport) Err() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.err
}

// RTT returns the smoothed round trip time of the connection.
func (t *Transport) RTT() time.Duration { return t.conn.ConnectionStats().SmoothedRTT }
