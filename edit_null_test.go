package fluxer_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/invaliduser231/fluxer-go"
)

func TestEditNull(t *testing.T) {
	for _, tc := range []struct {
		edit any
		want string
	}{
		{fluxer.ChannelEdit{Name: new("a"), Null: []string{"rtc_region", "nsfw_override"}}, `{"name":"a","nsfw_override":null,"rtc_region":null}`},
		{fluxer.ChannelEdit{ParentID: new("")}, `{"parent_id":""}`},
		{fluxer.RoleEdit{HoistPosition: new(3), Null: []string{"hoist_position"}}, `{"hoist_position":null}`},
		{fluxer.GuildEdit{Null: []string{"message_history_cutoff"}}, `{"message_history_cutoff":null}`},
		{fluxer.MemberEdit{Null: []string{"accent_color"}}, `{"accent_color":null}`},
		{fluxer.SoundboardSoundEdit{}, `{}`},
	} {
		got, err := json.Marshal(tc.edit)
		if err != nil || string(got) != tc.want {
			t.Errorf("got %s, want %s, %v", got, tc.want, err)
		}
	}
	for _, name := range []string{"region", "Null", "-", ""} {
		if _, err := json.Marshal(fluxer.ChannelEdit{Null: []string{name}}); err == nil || !strings.Contains(err.Error(), "no field") {
			t.Errorf("%q: got %v", name, err)
		}
	}
}
