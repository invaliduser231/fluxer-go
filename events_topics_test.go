package fluxer_test

import (
	"testing"
	"time"

	"github.com/invaliduser231/fluxer-go"
)

func TestSoundboardEvents(t *testing.T) {
	c := decodeEvent[*fluxer.GuildSoundboardSoundCreate](t, "GUILD_SOUNDBOARD_SOUND_CREATE",
		`{"sound_id":"9","name":"horn","volume":0.5,"emoji_id":null,"emoji_name":"x","guild_id":"3","available":true,"user_id":"7"}`)
	if c.ID != "9" || c.GuildID != "3" || c.UserID != "7" || c.Volume != 0.5 || !c.Available {
		t.Errorf("got %+v", c)
	}
	d := decodeEvent[*fluxer.GuildSoundboardSoundDelete](t, "GUILD_SOUNDBOARD_SOUND_DELETE", `{"guild_id":"3","sound_id":"9"}`)
	if d.GuildID != "3" || d.SoundID != "9" {
		t.Errorf("got %+v", d)
	}
	for _, name := range []string{"GUILD_SOUNDBOARD_SOUNDS_UPDATE", "SOUNDBOARD_SOUNDS"} {
		var sounds []fluxer.SoundboardSound
		switch e := decodeEvent[fluxer.Event](t, name, `{"guild_id":"3","soundboard_sounds":[{"sound_id":"9"}]}`).(type) {
		case *fluxer.GuildSoundboardSoundsUpdate:
			sounds = e.Sounds
		case *fluxer.SoundboardSounds:
			sounds = e.Sounds
		}
		if len(sounds) != 1 || sounds[0].ID != "9" {
			t.Errorf("%s: got %+v", name, sounds)
		}
	}
	e := decodeEvent[*fluxer.VoiceChannelEffectSend](t, "VOICE_CHANNEL_EFFECT_SEND",
		`{"channel_id":"31","guild_id":null,"user_id":"7","animation_type":null,"animation_id":4,"emoji":{"id":null,"name":"x","animated":false},"sound_id":"9","sound_volume":0.25}`)
	if e.AnimationType != nil || e.Emoji == nil || e.Emoji.Name != "x" || e.GuildID != "" || e.SoundVolume != 0.25 {
		t.Errorf("got %+v", e)
	}
}

func TestStageEvents(t *testing.T) {
	c := decodeEvent[*fluxer.StageCountsUpdate](t, "STAGE_COUNTS_UPDATE",
		`{"guild_id":"3","channel_id":"32","listener_count":40,"speaker_count":2,"request_count":1,"video_enabled":true}`)
	if c.ChannelID != "32" || c.ListenerCount != 40 || c.SpeakerCount != 2 || c.RequestCount != 1 || !c.VideoEnabled {
		t.Errorf("got %+v", c)
	}
	l := decodeEvent[*fluxer.StageAudienceListUpdate](t, "STAGE_AUDIENCE_LIST_UPDATE", `{"guild_id":"3","channel_id":"32","count":1,"ops":[
		{"op":"SYNC","range":[0,99],"items":[{"user_id":"7","connection_id":"c","suppress":true,"user":{"username":"anna"},"nick":"An","moderator":true}]}]}`)
	if m := l.Ops[0].Items[0]; l.Count != 1 || l.Ops[0].Range != [2]int{0, 99} || m.User.Username != "anna" || *m.Nick != "An" || !m.Moderator {
		t.Errorf("got %+v", l)
	}
	if q := decodeEvent[*fluxer.VoiceJoinQueued](t, "VOICE_JOIN_QUEUED", `{"guild_id":"3","channel_id":"32","retry_after_ms":4500}`); q.RetryAfter() != 4500*time.Millisecond {
		t.Errorf("got %v", q.RetryAfter())
	}
}

func TestPollVoteEvents(t *testing.T) {
	v := decodeEvent[*fluxer.MessagePollVoteAdd](t, "MESSAGE_POLL_VOTE_ADD", `{"user_id":"7","channel_id":"30","message_id":"1","answer_id":2,"guild_id":"3"}`)
	if v.UserID != "7" || v.AnswerID != 2 || v.MessageID != "1" || v.GuildID != "3" {
		t.Errorf("got %+v", v)
	}
	m := decodeEvent[*fluxer.MessagePollVoteRemoveMany](t, "MESSAGE_POLL_VOTE_REMOVE_MANY", `{"channel_id":"30","message_id":"1","votes":[{"answer_id":1},{}]}`)
	if len(m.Votes) != 2 || m.Votes[0].AnswerID != 1 || m.Votes[1] != (fluxer.PollVote{}) {
		t.Errorf("got %+v", m)
	}
}

func TestAccountEvents(t *testing.T) {
	s := decodeEvent[*fluxer.SessionsReplace](t, "SESSIONS_REPLACE", `[{"session_id":"all","status":"online"},{"session_id":"s1","status":"idle","afk":true}]`)
	if len(*s) != 2 || (*s)[1].SessionID != "s1" || !(*s)[1].AFK {
		t.Errorf("got %+v", s)
	}
	if p := decodeEvent[*fluxer.UserPinnedDMsUpdate](t, "USER_PINNED_DMS_UPDATE", `["40","41"]`); len(*p) != 2 || (*p)[1] != "41" {
		t.Errorf("got %+v", p)
	}
	r := decodeEvent[*fluxer.RelationshipAdd](t, "RELATIONSHIP_ADD", `{"id":"7","type":3,"user":{"id":"7","username":"anna"},"nickname":null}`)
	if r.Type != fluxer.RelationshipIncomingRequest || r.User == nil || r.User.Username != "anna" {
		t.Errorf("got %+v", r)
	}
	if a := decodeEvent[*fluxer.MessageAck](t, "MESSAGE_ACK", `{"channel_id":"40","message_id":"1","mention_count":0,"version":"12"}`); a.Version != "12" || a.MessageID != "1" {
		t.Errorf("got %+v", a)
	}
}

func TestStreamEvents(t *testing.T) {
	c := decodeEvent[*fluxer.StreamCreate](t, "STREAM_CREATE",
		`{"stream_key":"guild:3:31:7","rtc_server_id":"99","rtc_channel_id":"31","region":"eu","viewer_ids":["8"],"paused":true}`)
	if c.RTCServerID != "99" || c.Region != "eu" || !c.Paused || len(c.ViewerIDs) != 1 {
		t.Errorf("got %+v", c)
	}
	if s := decodeEvent[*fluxer.StreamServerUpdate](t, "STREAM_SERVER_UPDATE", `{"token":"","stream_key":"call:40:7","guild_id":null,"endpoint":null}`); s.Endpoint != "" || s.StreamKey != "call:40:7" {
		t.Errorf("got %+v", s)
	}
}

func TestStreamKey(t *testing.T) {
	for _, tc := range []struct {
		text string
		key  fluxer.StreamKey
		ok   bool
	}{
		{"guild:3:31:7", fluxer.StreamKey{GuildID: "3", ChannelID: "31", OwnerID: "7"}, true},
		{"call:40:7", fluxer.StreamKey{ChannelID: "40", OwnerID: "7"}, true},
		{"call:3:31:7", fluxer.StreamKey{}, false},
		{"guild:3:31:x", fluxer.StreamKey{}, false},
		{"", fluxer.StreamKey{}, false},
	} {
		key, ok := fluxer.ParseStreamKey(tc.text)
		if key != tc.key || ok != tc.ok {
			t.Errorf("%q: got %+v, %v", tc.text, key, ok)
		}
		if ok && key.String() != tc.text {
			t.Errorf("%q encodes as %q", tc.text, key)
		}
	}
}

func TestExtendedEventFields(t *testing.T) {
	g := decodeEvent[*fluxer.GuildCreate](t, "GUILD_CREATE", `{"id":"3","unavailable":false,"properties":{"name":"Test"},"soundboard":true,"soundboard_sounds":[{"sound_id":"9"}],
		"stage_instances":[{"id":"50","channel_id":"32","topic":"hi"}],"stage_counts":[{"channel_id":"32","speaker_count":2}],"visiting":true}`)
	if !g.Soundboard || len(g.SoundboardSounds) != 1 || g.StageInstances[0].Topic != "hi" || g.StageCounts[0].SpeakerCount != 2 || !g.Visiting {
		t.Errorf("got %+v", g)
	}
	u := decodeEvent[*fluxer.GuildUpdate](t, "GUILD_UPDATE", `{"id":"3","name":"New","soundboard":false}`)
	if u.Name != "New" || u.Soundboard == nil || *u.Soundboard {
		t.Errorf("got %+v", u)
	}
	r := decodeEvent[*fluxer.Ready](t, "READY", `{"session_id":"s","sessions":[{"session_id":"all","status":"online"}],"geoip_country_code":null,"latitude":"52.5","stage_voice_states":true}`)
	if r.GeoIPCountryCode != "" || r.Latitude != "52.5" || !r.StageVoiceStates || len(r.Sessions) != 1 {
		t.Errorf("got %+v", r)
	}
	tm := decodeEvent[*fluxer.ThreadMembersUpdate](t, "THREAD_MEMBERS_UPDATE", `{"id":"33","added_members":[{"user_id":"7","presence":{"status":"idle"}}]}`)
	if a := tm.AddedMembers[0]; a.UserID != "7" || a.Presence == nil || a.Presence.Status != "idle" {
		t.Errorf("got %+v", tm)
	}
}
