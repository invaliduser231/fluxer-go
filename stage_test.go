package fluxer_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/invaliduser231/fluxer-go"
)

func TestStageInstance(t *testing.T) {
	srv, c := setup(t)
	ctx := context.Background()
	srv.AddChannel(fluxer.Channel{ID: "50", GuildID: "3", Type: fluxer.ChannelStage})
	srv.AddChannel(fluxer.Channel{ID: "51", GuildID: "3", Type: fluxer.ChannelVoice})
	if _, err := c.CreateStageInstance(ctx, fluxer.NewStageInstance{ChannelID: "51", Topic: "Q&A"}); fluxer.ErrorCode(err) != fluxer.CodeChannelMustBeStage {
		t.Errorf("got %v", err)
	}
	s, err := c.CreateStageInstance(ctx, fluxer.NewStageInstance{ChannelID: "50", Topic: "Q&A"})
	if err != nil || s.GuildID != "3" || s.PrivacyLevel != fluxer.StageGuildOnly {
		t.Fatalf("got %+v, %v", s, err)
	}
	if s, err = c.ModifyStageInstance(ctx, "50", fluxer.StageInstanceEdit{Topic: new("News")}); err != nil || s.Topic != "News" {
		t.Errorf("got %+v, %v", s, err)
	}
	if s, err = c.StageInstance(ctx, "50"); err != nil || s.Topic != "News" {
		t.Errorf("got %+v, %v", s, err)
	}
	if err := c.DeleteStageInstance(ctx, "50", true); err != nil {
		t.Fatal(err)
	}
	if r := srv.Requests()[len(srv.Requests())-1]; r.Query.Get("disconnect_all") != "true" {
		t.Errorf("query %v", r.Query)
	}
	if _, live := srv.Stage("50"); live {
		t.Error("the stage is still live")
	}
}

func TestVoiceStates(t *testing.T) {
	srv, c := setup(t)
	ctx := context.Background()
	if _, err := c.CurrentVoiceState(ctx, "3"); fluxer.ErrorCode(err) != fluxer.CodeUnknownVoiceState {
		t.Errorf("got %v", err)
	}
	srv.SetVoiceState(fluxer.VoiceState{GuildID: "3", ChannelID: "50", UserID: "1000", Suppress: true})
	srv.SetVoiceState(fluxer.VoiceState{GuildID: "3", ChannelID: "50", UserID: "7"})
	at := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	last := func() string { return srv.Requests()[len(srv.Requests())-1].Body }

	if err := c.ModifyCurrentVoiceState(ctx, "3", fluxer.VoiceStateEdit{ChannelID: "50", RequestToSpeak: &at}); err != nil {
		t.Fatal(err)
	}
	v, err := c.CurrentVoiceState(ctx, "3")
	if err != nil || v.RequestToSpeakTimestamp == nil || !v.RequestToSpeakTimestamp.Equal(at) {
		t.Errorf("got %+v, %v", v, err)
	}
	if err := c.ModifyCurrentVoiceState(ctx, "3", fluxer.VoiceStateEdit{ChannelID: "50", RequestToSpeak: &time.Time{}}); err != nil {
		t.Fatal(err)
	}
	if body := last(); body != `{"channel_id":"50","request_to_speak_timestamp":null}` {
		t.Errorf("sent %s", body)
	}
	if err := c.SetStageSpeaker(ctx, "3", "50", "7", false); err != nil {
		t.Fatal(err)
	}
	if body := last(); body != `{"channel_id":"50","suppress":true}` {
		t.Errorf("sent %s", body)
	}
	if v, _ := srv.VoiceStateOf("3", "7"); !v.Suppress {
		t.Error("the speaker was not moved to the audience")
	}
}

func TestCheckVoiceServer(t *testing.T) {
	srv, c := setup(t)
	srv.Handle("POST /v1/voice/fluxer-voice/server-checks", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"down"}`))
	})
	status, err := c.CheckVoiceServer(context.Background(), "c1", "voice.test")
	if err != nil || status != fluxer.VoiceServerDown {
		t.Errorf("got %q, %v", status, err)
	}
	if body := srv.Requests()[0].Body; body != `{"connection_id":"c1","endpoint":"voice.test"}` {
		t.Errorf("sent %s", body)
	}
}
