package fluxervoice_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/invaliduser231/fluxer-go/voice/internal/media"
)

// proxy forwards signalling and can cut every connection.
type proxy struct {
	url string

	mu     sync.Mutex
	conns  []net.Conn
	count  int
	reject time.Time
}

func newProxy(t *testing.T, endpoint string) *proxy {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	p := &proxy{url: "ws://" + l.Addr().String()}
	target := strings.TrimPrefix(endpoint, "ws://")
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", target)
			p.mu.Lock()
			if err != nil || time.Now().Before(p.reject) {
				p.mu.Unlock()
				_ = in.Close()
				continue
			}
			p.conns = append(p.conns, in, out)
			p.count++
			p.mu.Unlock()
			go func() { _, _ = io.Copy(out, in); _ = out.Close() }()
			go func() { _, _ = io.Copy(in, out); _ = in.Close() }()
		}
	}()
	return p
}

func (p *proxy) cut(outage time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reject = time.Now().Add(outage)
	for _, c := range p.conns {
		_ = c.Close()
	}
	p.conns = nil
}

func (p *proxy) accepted() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.count
}

// pictures encodes two seconds of a test pattern.
func pictures(t *testing.T, codec media.Codec) [][]byte {
	t.Helper()
	args := []string{"-loglevel", "error", "-f", "lavfi", "-i", "testsrc=duration=2:size=640x360:rate=30", "-pix_fmt", "yuv420p"}
	if codec == media.H264 {
		args = append(args, "-c:v", "libopenh264", "-b:v", "1M", "-g", "30", "-bsf:v", "h264_metadata=aud=insert", "-f", "h264", "-")
	} else {
		args = append(args, "-c:v", "libvpx", "-deadline", "realtime", "-b:v", "1M", "-g", "30", "-f", "ivf", "-")
	}
	out, err := exec.Command("ffmpeg", args...).Output()
	if err != nil {
		t.Skipf("ffmpeg cannot encode %s: %v", codec, err)
	}
	if codec == media.H264 {
		return annexB(out)
	}
	var frames [][]byte
	for b := out[32:]; len(b) > 12; {
		n := int(binary.LittleEndian.Uint32(b))
		frames = append(frames, b[12:12+n])
		b = b[12+n:]
	}
	return frames
}

func annexB(b []byte) [][]byte {
	aud := []byte{0, 0, 0, 1, 9}
	var out [][]byte
	for len(b) > 0 {
		end := bytes.Index(b[1:], aud)
		if end < 0 {
			return append(out, b)
		}
		out = append(out, b[:end+1])
		b = b[end+1:]
	}
	return out
}
