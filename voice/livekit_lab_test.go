package voice_test

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"

	"github.com/invaliduser231/fluxer-go"
	"github.com/invaliduser231/fluxer-go/voice"
	"github.com/invaliduser231/fluxer-go/voice/internal/voicelab"
	"github.com/livekit/protocol/auth"
)

// liveKit joins a room on the LiveKit server named by FLUXER_LIVEKIT_LAB.
func liveKit(t *testing.T, room, user, key string, opts voice.Options) voice.Room {
	t.Helper()
	endpoint := os.Getenv("FLUXER_LIVEKIT_LAB")
	if endpoint == "" {
		t.Skip("FLUXER_LIVEKIT_LAB is not set")
	}
	token, err := auth.NewAccessToken("labkey", "labsecretlabsecretlabsecretlabsecret").
		SetIdentity("user_" + user + "_c" + user).
		SetVideoGrant(&auth.VideoGrant{RoomJoin: true, Room: room}).ToJWT()
	if err != nil {
		t.Fatal(err)
	}
	g := voice.Grant{UserID: user, VoiceServerUpdate: fluxer.VoiceServerUpdate{Endpoint: endpoint, Token: token, E2EEKey: key}}
	r, err := voice.Connect(t.Context(), g, opts, func(error, bool) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	return r
}

func TestLabLiveKit(t *testing.T) {
	for name, key := range map[string]string{"plain": "", "encrypted": "room-key-from-fluxer"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			room := voicelab.ID()
			tracks := make(chan *voice.Track, 4)
			a := liveKit(t, room, "1", key, voice.Options{})
			liveKit(t, room, "2", key, voice.Options{ReceiveVideo: true, OnTrack: func(tr *voice.Track) { tracks <- tr }})
			spy := make(chan *voice.Track, 4)
			if key != "" {
				liveKit(t, room, "3", "another key", voice.Options{OnTrack: func(tr *voice.Track) { spy <- tr }})
			}

			mic, err := a.Audio(voice.Microphone, "audio")
			if err != nil {
				t.Fatal(err)
			}
			codec, frames := voice.VP8, vp8(t)
			if key != "" {
				if _, err := a.Video(voice.Camera, voice.VideoOptions{Codec: voice.VP8, FrameRate: 30}); err == nil {
					t.Error("LiveKit cannot encrypt VP8, but nothing was reported")
				}
				codec, frames = voice.H264, h264(t)
			}
			camera, err := a.Video(voice.Camera, voice.VideoOptions{Codec: codec, FrameRate: 30, Width: 640, Height: 360})
			if err != nil {
				t.Fatal(err)
			}
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			go func() {
				for i := 0; ctx.Err() == nil; i++ {
					_ = mic.WriteOpus([]byte{31 << 3, 0xab, byte(i)})
					_ = camera.WriteFrame(frames[i%len(frames)])
					time.Sleep(20 * time.Millisecond)
				}
			}()
			for range 2 {
				var tr *voice.Track
				select {
				case tr = <-tracks:
				case <-time.After(10 * time.Second):
					t.Fatal("no track")
				}
				if tr.UserID != "1" || tr.ConnectionID != "c1" {
					t.Errorf("track of %s %s", tr.UserID, tr.ConnectionID)
				}
				f := count(t, tr, 20)
				// LiveKit may send silence of its own first.
				for i := 0; tr.Kind == voice.Microphone && !bytes.HasPrefix(f.Data, []byte{31 << 3, 0xab}); i++ {
					if f = count(t, tr, 1); i == 50 {
						t.Fatalf("audio frame %s %x", f.Codec, f.Data)
					}
				}
				if tr.Kind == voice.Camera && f.Codec != codec {
					t.Errorf("video in %s", f.Codec)
				}
			}
			if key == "" {
				return
			}
			tr := <-spy
			wait, done := context.WithTimeout(t.Context(), time.Second)
			defer done()
			if f, err := tr.ReadFrame(wait); err == nil {
				t.Errorf("read %x with the wrong key", f.Data)
			}
		})
	}
}
