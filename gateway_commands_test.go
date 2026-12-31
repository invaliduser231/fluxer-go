package fluxer_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/invaliduser231/fluxer-go"
	"github.com/invaliduser231/fluxer-go/fluxertest"
)

func connect(t *testing.T, srv *fluxertest.Server) (*fluxer.Session, chan fluxer.Event) {
	t.Helper()
	events := make(chan fluxer.Event, 100)
	ready := make(chan struct{}, 1)
	s := &fluxer.Session{URL: srv.GatewayURL(), Token: srv.Token, Handler: func(name string, data json.RawMessage) {
		e, err := fluxer.Decode(name, data)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if name == "READY" {
			ready <- struct{}{}
		}
		if e != nil {
			events <- e
		}
	}}
	runSession(t, s)
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("no READY")
	}
	return s, events
}

func next[T fluxer.Event](t *testing.T, events chan fluxer.Event) T {
	t.Helper()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case e := <-events:
			if out, ok := e.(T); ok {
				return out
			}
		case <-timeout:
			var want T
			t.Fatalf("no %T", want)
		}
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestFluxerVoiceGrants(t *testing.T) {
	srv, _ := guildSetup(t)
	srv.SetFluxerVoice(true)
	srv.EditVoiceGrants(func(g *fluxer.VoiceServerUpdate) { g.NativeDesktop = true })
	s, events := connect(t, srv)
	ctx := context.Background()

	check(t, s.UpdateVoiceState(ctx, fluxer.VoiceStateCommand{GuildID: "3", ChannelID: "31"}))
	if e := next[*fluxer.GatewayError](t, events); e.Code != fluxer.VoiceE2EERequired || !e.FluxerVoice {
		t.Errorf("refusal %+v", e)
	}
	check(t, s.UpdateVoiceState(ctx, fluxer.VoiceStateCommand{GuildID: "3", ChannelID: "31", FluxerVoice: true}))
	if st := next[*fluxer.VoiceStateUpdate](t, events); !st.FluxerVoice {
		t.Errorf("state %+v", st)
	}
	grant := next[*fluxer.VoiceServerUpdate](t, events)
	if !grant.FluxerVoice || !grant.NativeDesktop || grant.RegionID == "" || grant.Token == "" {
		t.Errorf("grant %+v", grant)
	}
	srv.LoseVoiceServer()
	if g := next[*fluxer.VoiceServerUpdate](t, events); g.Endpoint != "" || !g.FluxerVoice || g.ConnectionID != grant.ConnectionID {
		t.Errorf("lost %+v", g)
	}
	srv.RenewVoiceGrants()
	if g := next[*fluxer.VoiceServerUpdate](t, events); g.Endpoint == "" || g.Token == grant.Token {
		t.Errorf("renewed %+v", g)
	}
	srv.QueueNextVoice(1500 * time.Millisecond)
	check(t, s.UpdateVoiceState(ctx, fluxer.VoiceStateCommand{GuildID: "3", ChannelID: "32", FluxerVoice: true}))
	if q := next[*fluxer.VoiceJoinQueued](t, events); q.ChannelID != "32" || q.RetryAfter() != 1500*time.Millisecond {
		t.Errorf("queued %+v", q)
	}
}

func TestStreamCommands(t *testing.T) {
	srv, _ := guildSetup(t)
	srv.SetFluxerVoice(true)
	s, events := connect(t, srv)
	ctx := context.Background()

	check(t, s.CreateStream(ctx, "3", "31"))
	if d := next[*fluxer.StreamDelete](t, events); d.Reason != fluxer.StreamEndUnauthorized {
		t.Errorf("refusal %+v", d)
	}
	check(t, s.UpdateVoiceState(ctx, fluxer.VoiceStateCommand{GuildID: "3", ChannelID: "31", FluxerVoice: true}))
	next[*fluxer.VoiceServerUpdate](t, events)
	check(t, s.CreateStream(ctx, "3", "31"))
	if st := next[*fluxer.VoiceStateUpdate](t, events); !st.SelfStream {
		t.Errorf("state %+v", st)
	}
	created := next[*fluxer.StreamCreate](t, events)
	key, ok := fluxer.ParseStreamKey(created.StreamKey)
	if !ok || key != (fluxer.StreamKey{GuildID: "3", ChannelID: "31", OwnerID: "1000"}) {
		t.Fatalf("key %q", created.StreamKey)
	}
	if u := next[*fluxer.StreamServerUpdate](t, events); u.Endpoint == "" || u.Token == "" {
		t.Errorf("grant %+v", u)
	}
	check(t, s.SetStreamPaused(ctx, key, true))
	if u := next[*fluxer.StreamUpdate](t, events); !u.Paused {
		t.Errorf("update %+v", u)
	}
	check(t, s.PingStream(ctx, key))
	next[*fluxer.StreamServerUpdate](t, events)
	check(t, s.DeleteStream(ctx, key))
	if d := next[*fluxer.StreamDelete](t, events); d.Reason != fluxer.StreamEndUserRequested || len(srv.Streams()) != 0 {
		t.Errorf("deleted %+v", d)
	}
	other := fluxer.StreamKey{GuildID: "3", ChannelID: "31", OwnerID: "7"}
	srv.AddStream(other)
	check(t, s.WatchStream(ctx, other))
	if c := next[*fluxer.StreamCreate](t, events); len(c.ViewerIDs) != 1 || c.ViewerIDs[0] != "1000" {
		t.Errorf("watched %+v", c)
	}
	if got := string(srv.Commands(18)[0]); got != `{"channel_id":"31","guild_id":"3","type":"guild"}` {
		t.Errorf("sent %s", got)
	}
}

func TestRequestSoundboardSounds(t *testing.T) {
	srv, _ := guildSetup(t)
	srv.SetSoundboardSounds("3", fluxer.SoundboardSound{ID: "9", Name: "horn"})
	s, events := connect(t, srv)
	check(t, s.RequestSoundboardSounds(context.Background(), []string{"3", "4"}))
	if e := next[*fluxer.SoundboardSounds](t, events); e.GuildID != "3" || len(e.Sounds) != 1 || e.Sounds[0].Name != "horn" {
		t.Errorf("got %+v", e)
	}
}

func TestRequestForumUnreads(t *testing.T) {
	srv, _ := guildSetup(t)
	srv.AddChannel(fluxer.Channel{ID: "60", GuildID: "3", ParentID: "59", Type: fluxer.ThreadPublic})
	srv.AddMessage(fluxer.Message{ID: "61", ChannelID: "60"})
	srv.AddMessage(fluxer.Message{ID: "62", ChannelID: "60"})
	s, events := connect(t, srv)
	check(t, s.RequestForumUnreads(context.Background(), fluxer.ForumUnreadsRequest{GuildID: "3", ChannelID: "59",
		Threads: []fluxer.ForumUnreadThread{{ThreadID: "60", AckMessageID: "61"}, {ThreadID: "60"}, {ThreadID: "30"}}}))
	e := next[*fluxer.ForumUnreads](t, events)
	if len(e.Threads) != 2 || e.Threads[0].Count != 1 || !e.Threads[1].Missing {
		t.Errorf("got %+v", e)
	}
}

func TestSendVoiceSignal(t *testing.T) {
	srv, _ := guildSetup(t)
	s, events := connect(t, srv)
	check(t, s.SendVoiceSignal(context.Background(), fluxer.VoiceSignalCommand{GuildID: "3", ChannelID: "31", To: "c2", Data: map[string]string{"type": "offer"}}))
	waitFor(t, "signal", func() bool { return len(srv.Commands(13)) == 1 })
	if got := string(srv.Commands(13)[0]); got != `{"guild_id":"3","channel_id":"31","to":"c2","data":{"type":"offer"}}` {
		t.Errorf("sent %s", got)
	}
	srv.Dispatch("VOICE_SIGNAL", map[string]any{"channel_id": "31", "from": "c2", "user_id": "7", "data": map[string]any{"sdp": "v=0"}})
	if e := next[*fluxer.VoiceSignal](t, events); e.From != "c2" || string(e.Data) != `{"sdp":"v=0"}` {
		t.Errorf("got %+v", e)
	}
}

func TestStatusUpdateCustomStatus(t *testing.T) {
	for want, st := range map[string]fluxer.StatusUpdate{
		`{"status":"online","afk":false,"mobile":false}`:                      {Status: fluxer.StatusOnline},
		`{"afk":false,"custom_status":null,"mobile":false,"status":"online"}`: {Status: fluxer.StatusOnline, ClearCustomStatus: true},
		`{"status":"online","afk":false,"mobile":false,"custom_status":{}}`:   {Status: fluxer.StatusOnline, CustomStatus: &fluxer.CustomStatus{}},
	} {
		if data, err := json.Marshal(&st); err != nil || string(data) != want {
			t.Errorf("got %s, %v, want %s", data, err, want)
		}
	}
}

func TestSubscriptionClearing(t *testing.T) {
	data, _ := json.Marshal(fluxer.GuildSubscription{Members: []string{}, StageWatch: []string{}, StageAudience: map[string][][2]int{"32": {}}, SyncNonce: 2,
		MemberListChannels: map[string][][2]int{"30": {{0, 99}}}, MemberListOps: fluxer.MemberListOrdered})
	want := `{"sync_nonce":2,"member_list_channels":{"30":[[0,99]]},"member_list_ops":1,"members":[],"stage_audience":{"32":[]},"stage_watch":[]}`
	if string(data) != want {
		t.Errorf("got %s", data)
	}
}
