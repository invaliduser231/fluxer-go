package state_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/invaliduser231/fluxer-go"
	"github.com/invaliduser231/fluxer-go/state"
)

func soundNames(c *state.Cache, guildID string) string {
	out := ""
	for _, s := range c.SoundboardSounds(guildID) {
		out += s.ID + s.Name + " "
	}
	return out
}

func TestSoundboard(t *testing.T) {
	c := setup(t)
	if c.SoundboardEnabled("3") {
		t.Fatal("soundboard on without being announced")
	}
	var olds []string
	state.OnChange(c, func(old *fluxer.SoundboardSound, _ *fluxer.GuildSoundboardSoundUpdate) { olds = append(olds, old.Name) })
	state.OnChange(c, func(old *fluxer.SoundboardSound, _ *fluxer.GuildSoundboardSoundDelete) { olds = append(olds, old.Name) })

	feed(t, c, "GUILD_SOUNDBOARD_SOUNDS_UPDATE", fluxer.GuildSoundboardSoundsUpdate{GuildID: "3", Sounds: []fluxer.SoundboardSound{{ID: "80", Name: "a"}, {ID: "81", Name: "b"}}})
	feed(t, c, "GUILD_SOUNDBOARD_SOUND_CREATE", fluxer.SoundboardSound{ID: "82", Name: "c", GuildID: "3"})
	feed(t, c, "GUILD_SOUNDBOARD_SOUND_UPDATE", fluxer.SoundboardSound{ID: "80", Name: "A", GuildID: "3"})
	feed(t, c, "GUILD_SOUNDBOARD_SOUNDS_UPDATE", fluxer.GuildSoundboardSoundsUpdate{GuildID: "3", Sounds: []fluxer.SoundboardSound{{ID: "81", Name: "B"}}})
	if got := soundNames(c, "3"); got != "80A 81B 82c " || !c.SoundboardEnabled("3") {
		t.Errorf("got %q", got)
	}
	feed(t, c, "GUILD_SOUNDBOARD_SOUND_DELETE", fluxer.GuildSoundboardSoundDelete{GuildID: "3", SoundID: "82"})
	if len(olds) != 2 || olds[0] != "a" || olds[1] != "c" {
		t.Errorf("old values %v", olds)
	}
	if s, ok := c.SoundboardSoundByName("3", "b"); !ok || s.ID != "81" || s.GuildID != "3" {
		t.Errorf("by name %+v", s)
	}
	if n := c.Stats().SoundboardSounds; n != 2 {
		t.Errorf("stats count %d", n)
	}
	feed(t, c, "SOUNDBOARD_SOUNDS", fluxer.SoundboardSounds{GuildID: "3", Sounds: []fluxer.SoundboardSound{{ID: "90", Name: "x"}}})
	if got := soundNames(c, "3"); got != "90x " {
		t.Errorf("after the full list %q", got)
	}
	c.Handle("GUILD_UPDATE", json.RawMessage(`{"id":"3","name":"Test","soundboard":false}`))
	if got := soundNames(c, "3"); got != "" || c.SoundboardEnabled("3") {
		t.Errorf("after switching off %q", got)
	}
}

func TestSoundboardFromGuildCreate(t *testing.T) {
	const create = `{"id":"3","properties":{"name":"Test"},"soundboard":true,"soundboard_sounds":[{"sound_id":"80","name":"a"}]}`
	c := setup(t)
	c.Handle("GUILD_CREATE", json.RawMessage(create))
	if soundNames(c, "3") != "80a " || !c.SoundboardEnabled("3") {
		t.Errorf("got %q", soundNames(c, "3"))
	}
	feed(t, c, "GUILD_DELETE", fluxer.GuildDelete{ID: "3"})
	if soundNames(c, "3") != "" {
		t.Error("sounds kept after leaving")
	}
	off := state.New(state.WithoutFlags(state.FlagSoundboard))
	off.Handle("GUILD_CREATE", json.RawMessage(create))
	if soundNames(off, "3") != "" || !off.SoundboardEnabled("3") {
		t.Error("flag not respected")
	}
}

func TestResolverSoundboardAndStages(t *testing.T) {
	srv, c, r := resolverSetup(t)
	ctx := context.Background()
	srv.SetSoundboardSounds("3", fluxer.SoundboardSound{ID: "80", Name: "horn"})
	srv.AddChannel(fluxer.Channel{ID: "32", GuildID: "3", Type: fluxer.ChannelStage})
	if _, err := r.StageInstance(ctx, "3", "32"); err == nil {
		t.Error("found a stage that is not live")
	}
	if _, err := srv.Client().CreateStageInstance(ctx, fluxer.NewStageInstance{ChannelID: "32", Topic: "hello"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if s, err := r.SoundboardSounds(ctx, "3"); err != nil || len(s) != 1 || s[0].Name != "horn" {
			t.Errorf("sounds %+v, %v", s, err)
		}
		if st, err := r.StageInstance(ctx, "3", "32"); err != nil || st.Topic != "hello" {
			t.Errorf("stage %+v, %v", st, err)
		}
	}
	if st := c.Stats(); st.Hits != 2 || st.Misses != 3 || st.SoundboardSounds != 1 || st.StageInstances != 1 {
		t.Errorf("stats %+v", st)
	}
}
