package fluxer_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/invaliduser231/fluxer-go"
)

func TestDiscoverDetails(t *testing.T) {
	doc := `{"api_code_version":4,"version":"2026.1201.1",
		"endpoints":{"api_public":"http://api.test","gateway":"ws://gw.test","static_cdn":"http://cdn.test/"},
		"features":{"fluxer_voice":true,"soundboard":true,"tag_style":"none"},
		"limits":{"version":2,"traitDefinitions":["premium"],"rules":[
			{"id":"boost","filters":{"guildFeatures":["MORE_SOUNDBOARD"]},"overrides":{"max_message_length":3000}},
			{"id":"base","overrides":{"max_message_length":2500}},
			{"id":"premium","filters":{"traits":["premium"]},"overrides":{"max_message_length":4000}}]},
		"notice":{"id":"1","message":"Maintenance","url":null,"starts_at":null,"ends_at":"2027-01-01T00:00:00.000Z"},
		"guild_badges":[{"id":"8","name":"Gold","description":null,"asset_url":"http://m.test/8.webp","href":null}],
		"voice_origins":["wss://*.voice.test"]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(doc)) }))
	t.Cleanup(srv.Close)
	inst, err := fluxer.Discover(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if inst.StaticCDN != "http://cdn.test" || !inst.Features.FluxerVoice || inst.Features.TagStyle != fluxer.TagStyleNone ||
		inst.Notice.EndsAt.Year() != 2027 || inst.GuildBadges[0].Name != "Gold" || len(inst.VoiceOrigins) != 1 || string(inst.Document) != doc {
		t.Errorf("got %+v", inst)
	}
	if !inst.Features.DiscoveryEnabled {
		t.Error("discovery is on unless the instance turns it off")
	}
	for _, tc := range []struct {
		traits, features []string
		want             int64
	}{
		{nil, nil, 2500},
		{nil, []string{fluxer.FeatureMoreSoundboard}, 3000},
		{[]string{"premium"}, []string{fluxer.FeatureMoreSoundboard}, 4000},
	} {
		if got := inst.Limits.Limit(fluxer.LimitMessageLength, 2000, tc.traits, tc.features); got != tc.want {
			t.Errorf("%v %v: got %d, want %d", tc.traits, tc.features, got, tc.want)
		}
	}
	if got := inst.Limits.Limit(fluxer.LimitPollAnswers, 10, nil, nil); got != 10 {
		t.Errorf("unset limit got %d", got)
	}
}

func TestGuildBadges(t *testing.T) {
	srv, c := setup(t)
	srv.Handle("GET /v1/instance/badges", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"version":"v2","badges":[{"id":"8","name":"Gold","asset_url":"x","position":"1"}],"next":"` + r.URL.Query().Get("after") + `n"}`))
	})
	ctx := context.Background()
	if bs, err := c.GuildBadges(ctx, []string{"8", "9"}); err != nil || len(bs) != 1 || srv.Requests()[0].Query.Get("ids") != "8,9" {
		t.Errorf("got %+v, %v", bs, err)
	}
	if p, err := c.GuildBadgesPage(ctx, "a", 5); err != nil || p.Next != "an" || p.Version != "v2" {
		t.Errorf("got %+v, %v", p, err)
	}
}
