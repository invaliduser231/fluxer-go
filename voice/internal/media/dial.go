package media

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"time"

	"github.com/quic-go/quic-go"
)

const (
	setupTimeout   = 5 * time.Second
	eyeballsDelay  = 250 * time.Millisecond
	dialAddrsMax   = 4
	idleTimeout    = 45 * time.Second
	keepAlive      = 10 * time.Second
	keyframeLenMax = 4_768_010
)

var quicConfig = &quic.Config{
	HandshakeIdleTimeout:           setupTimeout,
	MaxIdleTimeout:                 idleTimeout,
	KeepAlivePeriod:                keepAlive,
	EnableDatagrams:                true,
	MaxIncomingStreams:             -1,
	MaxIncomingUniStreams:          16,
	InitialStreamReceiveWindow:     1 << 20,
	MaxStreamReceiveWindow:         keyframeLenMax,
	InitialConnectionReceiveWindow: 4 << 20,
	MaxConnectionReceiveWindow:     16 << 20,
}

// resolve returns the addresses to dial, alternating between the address families.
func resolve(ctx context.Context, host string, port int) ([]netip.AddrPort, error) {
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("media: invalid port %d", port)
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, errors.New("no address")
	}
	var first, second []netip.AddrPort
	for _, ip := range ips {
		ip = ip.Unmap()
		addr := netip.AddrPortFrom(ip, uint16(port))
		if ip.Is4() == ips[0].Unmap().Is4() {
			first = append(first, addr)
		} else {
			second = append(second, addr)
		}
	}
	var out []netip.AddrPort
	for i := 0; len(out) < dialAddrsMax && (i < len(first) || i < len(second)); i++ {
		if i < len(first) {
			out = append(out, first[i])
		}
		if i < len(second) {
			out = append(out, second[i])
		}
	}
	return out[:min(len(out), dialAddrsMax)], nil
}

type dialResult struct {
	conn *quic.Conn
	err  error
}

// dialAny races the addresses, starting the next one when the previous is slow or failed.
func dialAny(ctx context.Context, addrs []netip.AddrPort, dial func(context.Context, netip.AddrPort) (*quic.Conn, error)) (*quic.Conn, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan dialResult)
	next := time.NewTimer(0)
	defer next.Stop()
	var errs []error
	running := 0
	for len(addrs) > 0 || running > 0 {
		select {
		case <-next.C:
			if len(addrs) == 0 {
				continue
			}
			addr := addrs[0]
			addrs = addrs[1:]
			running++
			go func() {
				conn, err := dial(ctx, addr)
				results <- dialResult{conn, err}
			}()
			next.Reset(eyeballsDelay)
		case r := <-results:
			running--
			if r.err == nil {
				cancel()
				go discardDials(results, running)
				return r.conn, nil
			}
			errs = append(errs, r.err)
			next.Reset(0)
		}
	}
	return nil, errors.Join(errs...)
}

func discardDials(results <-chan dialResult, running int) {
	for range running {
		if r := <-results; r.err == nil {
			_ = r.conn.CloseWithError(CloseLeave, "")
		}
	}
}
