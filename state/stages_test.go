package state_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/invaliduser231/fluxer-go"
	"github.com/invaliduser231/fluxer-go/state"
)

const (
	stageGuild = `{"id":"3","properties":{"name":"Test"},"channels":[{"id":"32","type":13,"name":"stage"},{"id":"31","type":2}],
		"stage_instances":[{"id":"500","channel_id":"32","topic":"hello"}],
		"stage_counts":[{"channel_id":"32","listener_count":3,"speaker_count":1,"request_count":0,"video_enabled":true}],
		"voice_states":[{"channel_id":"32","user_id":"7","connection_id":"c7","version":1}]}`
	audience = `{"guild_id":"3","channel_id":"32","user_id":"8","connection_id":"c8","suppress":true,"version":%s}`
)

func stageSetup(t *testing.T, ready string) *state.Cache {
	t.Helper()
	c := state.New()
	c.Handle("READY", json.RawMessage(`{"user":{"id":"1000"}`+ready+`}`))
	c.Handle("GUILD_CREATE", json.RawMessage(stageGuild))
	return c
}

func users(states []fluxer.VoiceState) string {
	var ids []string
	for _, v := range states {
		ids = append(ids, v.UserID)
	}
	return strings.Join(ids, " ")
}

func TestStageInstances(t *testing.T) {
	c := stageSetup(t, "")
	if st, ok := c.StageInstance("3", "32"); !ok || st.Topic != "hello" || st.GuildID != "3" {
		t.Errorf("instance %+v", st)
	}
	var old string
	state.OnChange(c, func(o *fluxer.StageInstance, _ *fluxer.StageInstanceUpdate) { old = o.Topic })
	feed(t, c, "STAGE_INSTANCE_UPDATE", fluxer.StageInstance{ID: "500", GuildID: "3", ChannelID: "32", Topic: "new"})
	if st, _ := c.StageInstance("3", "32"); st.Topic != "new" || old != "hello" {
		t.Errorf("instance %+v, old %q", st, old)
	}
	feed(t, c, "STAGE_COUNTS_UPDATE", fluxer.StageCountsUpdate{GuildID: "3", StageCounts: fluxer.StageCounts{ChannelID: "32", ListenerCount: 9}})
	if n, ok := c.StageCounts("3", "32"); !ok || n.ListenerCount != 9 {
		t.Errorf("counts %+v", n)
	}
	feed(t, c, "PASSIVE_UPDATES", fluxer.PassiveUpdates{GuildID: "3", StageCounts: []fluxer.StageCounts{{ChannelID: "32", ListenerCount: 4}}})
	if n, _ := c.StageCounts("3", "32"); n.ListenerCount != 4 {
		t.Errorf("passive counts %+v", n)
	}
	feed(t, c, "STAGE_INSTANCE_DELETE", fluxer.StageInstance{ID: "500", GuildID: "3", ChannelID: "32"})
	if len(c.StageInstances("3")) != 0 {
		t.Error("instance kept after it ended")
	}
	feed(t, c, "CHANNEL_DELETE", fluxer.Channel{ID: "32", GuildID: "3"})
	if _, ok := c.StageCounts("3", "32"); ok {
		t.Error("counts kept without the channel")
	}
}

func TestStageAudienceIsNotKept(t *testing.T) {
	c := stageSetup(t, "")
	c.Handle("VOICE_STATE_UPDATE", json.RawMessage(strings.Replace(audience, "%s", `1,"request_to_speak_timestamp":"2026-12-30T10:00:00Z"`, 1)))
	if got := users(c.StageRequests("3", "32")); got != "8" || users(c.StageSpeakers("3", "32")) != "7" {
		t.Errorf("requests %q, speakers %q", got, users(c.StageSpeakers("3", "32")))
	}
	c.Handle("VOICE_STATE_UPDATE", json.RawMessage(strings.Replace(audience, "%s", "2", 1)))
	if got := users(c.VoiceStates("3")); got != "7" {
		t.Errorf("voice states %q", got)
	}
	feed(t, c, "VOICE_STATE_UPDATE", fluxer.VoiceState{GuildID: "3", ChannelID: "32", UserID: "1000", ConnectionID: "me", Suppress: true})
	feed(t, c, "VOICE_STATE_UPDATE", fluxer.VoiceState{GuildID: "3", ChannelID: "31", UserID: "9", ConnectionID: "c9", Suppress: true})
	if got := users(c.VoiceStates("3")); got != "7 9 1000" {
		t.Errorf("voice states %q", got)
	}
}

func TestStageAudienceWithAllVoiceStates(t *testing.T) {
	c := stageSetup(t, `,"stage_voice_states":true`)
	c.Handle("VOICE_STATE_UPDATE", json.RawMessage(strings.Replace(audience, "%s", "2", 1)))
	if got := users(c.VoiceStates("3")); got != "7 8" {
		t.Errorf("voice states %q", got)
	}
}

func TestStageVoiceStatesSync(t *testing.T) {
	c := stageSetup(t, "")
	feed(t, c, "VOICE_STATE_UPDATE", fluxer.VoiceState{GuildID: "3", ChannelID: "32", UserID: "1000", ConnectionID: "me", Suppress: true})
	feed(t, c, "VOICE_STATE_UPDATE", fluxer.VoiceState{GuildID: "3", ChannelID: "31", UserID: "9", ConnectionID: "c9"})
	feed(t, c, "STAGE_VOICE_STATES_SYNC", fluxer.StageVoiceStatesSync{GuildID: "3", ChannelID: "32",
		VoiceStates: []fluxer.VoiceState{{ChannelID: "32", UserID: "11", ConnectionID: "c11"}}})
	if got := users(c.VoiceStates("3")); got != "9 11 1000" {
		t.Errorf("voice states %q", got)
	}
}
