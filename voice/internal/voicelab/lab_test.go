package voicelab_test

import (
	"testing"

	"github.com/invaliduser231/fluxer-go/voice/internal/voicelab"
)

func TestJoinReachesReady(t *testing.T) {
	lab := voicelab.Open(t)
	guild, channel := voicelab.ID(), voicelab.ID()
	for name, m := range map[string]voicelab.Member{
		"voice":    {GuildID: guild, ChannelID: channel, UserID: "11", ConnectionID: "a-1"},
		"call":     {ChannelID: voicelab.ID(), UserID: "11", ConnectionID: "a-1"},
		"speaker":  {GuildID: guild, ChannelID: voicelab.ID(), UserID: "11", ConnectionID: "a-1", Stage: true, Speaker: true},
		"audience": {GuildID: guild, ChannelID: voicelab.ID(), UserID: "11", ConnectionID: "a-1", Stage: true},
		"stream":   {GuildID: guild, ChannelID: channel, UserID: "11", ConnectionID: "a-1", Stream: voicelab.ID(), Owner: "11"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			s, err := lab.Join(ctx, m, []map[string]any{
				{"type": "video", "rid": "100", "quality": 100, "active": true, "max_bitrate": 2_500_000, "max_framerate": 30},
				{"type": "screen", "rid": "s100", "quality": 100, "active": true, "max_bitrate": 9_000_000, "max_framerate": 60},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			t.Logf("%+v", s.Ready)
			if s.Ready.SSRC == 0 || len(s.Ready.ConnectToken) != 32 || s.Ready.Port == 0 {
				t.Fatalf("incomplete ready: %+v", s.Ready)
			}
		})
	}
}
