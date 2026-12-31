package voice

import (
	"bytes"
	"errors"
	"io"
	"os/exec"
	"testing"
	"time"
)

func TestOpusSteps(t *testing.T) {
	const celt10, celt20, silk60 = 30 << 3, 31 << 3, 3 << 3
	long := bytes.Repeat([]byte{7}, 300)
	three := joinOpus(celt20, [][]byte{{1}, long, {3, 3}})
	tests := []struct {
		name string
		in   [][]byte
		want [][]byte
		err  error
	}{
		{"20 ms passes through", [][]byte{{celt20, 9}}, [][]byte{{celt20, 9}}, nil},
		{"60 ms splits", [][]byte{three}, [][]byte{{celt20, 1}, append([]byte{celt20}, long...), {celt20, 3, 3}}, nil},
		{"equal pair splits", [][]byte{{celt20 | 1, 1, 2}}, [][]byte{{celt20, 1}, {celt20, 2}}, nil},
		{"10 ms joins", [][]byte{{celt10, 1}, {celt10, 2, 2}}, [][]byte{{celt10 | 3, 0x82, 1, 1, 2, 2}}, nil},
		{"60 ms SILK frame", [][]byte{{silk60, 1}}, nil, ErrOpusPacket},
		{"empty", [][]byte{{}}, nil, ErrOpusPacket},
		{"bad length", [][]byte{{celt20 | 2, 200, 1}}, nil, ErrOpusPacket},
		{"padding beyond the end", [][]byte{{celt20 | 3, 0x41, 9, 1}}, nil, ErrOpusPacket},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var s opusSteps
			var got [][]byte
			for _, p := range tt.in {
				out, err := s.push(p)
				if !errors.Is(err, tt.err) {
					t.Fatalf("got error %v", err)
				}
				got = append(got, out...)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %d packets, want %d", len(got), len(tt.want))
			}
			for i := range got {
				if !bytes.Equal(got[i], tt.want[i]) || OpusDuration(got[i]) != opusStep {
					t.Errorf("packet %d: %x, want %x", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestOggRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	w, err := NewOggWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	in := [][]byte{{0x18}, bytes.Repeat([]byte{4}, 255), bytes.Repeat([]byte{8}, 700)}
	for _, p := range in {
		if err := w.WriteOpus(p); err != nil {
			t.Fatal(err)
		}
	}
	r := newOggPackets(&buf)
	for i, want := range in {
		if got, err := r.next(); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("packet %d: %x, %v", i, got, err)
		}
	}
	if _, err := r.next(); !errors.Is(err, io.EOF) {
		t.Errorf("got %v at the end", err)
	}
	if _, err := newOggPackets(bytes.NewReader([]byte("RIFF, this is not an ogg stream"))).next(); !errors.Is(err, errOgg) {
		t.Errorf("got %v for foreign data", err)
	}
}

func TestOggFromFFmpeg(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	for _, ms := range []string{"10", "20", "60"} {
		out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "sine=duration=2",
			"-c:a", "libopus", "-frame_duration", ms, "-f", "ogg", "-").Output()
		if err != nil {
			t.Skip("ffmpeg cannot encode opus")
		}
		r := newOggPackets(bytes.NewReader(out))
		var s opusSteps
		var total time.Duration
		for {
			p, err := r.next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			steps, err := s.push(p)
			if err != nil {
				t.Fatalf("%s ms: %v", ms, err)
			}
			for _, step := range steps {
				if OpusDuration(step) != opusStep {
					t.Fatalf("%s ms: step of %s", ms, OpusDuration(step))
				}
				total += opusStep
			}
		}
		if total < 2*time.Second || total > 2100*time.Millisecond {
			t.Errorf("%s ms: got %s of audio", ms, total)
		}
	}
}
