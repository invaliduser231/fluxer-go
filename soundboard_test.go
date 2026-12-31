package fluxer_test

import (
	"context"
	"testing"

	"github.com/invaliduser231/fluxer-go"
)

func TestSoundboard(t *testing.T) {
	srv, c := setup(t)
	ctx := context.Background()
	srv.SetSoundboardSounds("", fluxer.SoundboardSound{ID: "1", Name: "Quack", Volume: 1, EmojiName: "\U0001F986", Available: true})
	if ss, err := c.DefaultSoundboardSounds(ctx); err != nil || len(ss) != 1 || ss[0].GuildID != "" {
		t.Fatalf("got %+v, %v", ss, err)
	}
	s, err := c.CreateSoundboardSound(ctx, "3", fluxer.NewSoundboardSound{Name: "airhorn", Sound: "data:audio/mpeg;base64,AA==", Volume: new(0.0), EmojiID: "77"})
	if err != nil || s.Volume != 0 || s.EmojiID != "77" || !s.Available {
		t.Fatalf("got %+v, %v", s, err)
	}
	if s, err = c.ModifySoundboardSound(ctx, "3", s.ID, fluxer.SoundboardSoundEdit{Null: []string{"emoji_id", "volume"}}); err != nil || s.EmojiID != "" || s.Volume != 1 || s.Name != "airhorn" {
		t.Errorf("got %+v, %v", s, err)
	}
	if body := srv.Requests()[len(srv.Requests())-1].Body; body != `{"emoji_id":null,"volume":null}` {
		t.Errorf("sent %s", body)
	}
	if list, err := c.SoundboardSounds(ctx, "3"); err != nil || len(list) != 1 || list[0].ID != s.ID {
		t.Errorf("got %+v, %v", list, err)
	}
	if one, err := c.SoundboardSound(ctx, "3", s.ID); err != nil || one.URL("https://media.test") != "https://media.test/soundboard-sounds/"+s.ID {
		t.Errorf("got %+v, %v", one, err)
	}
	if err := c.SendSoundboardSound(ctx, "50", s.ID, "3"); err != nil {
		t.Fatal(err)
	}
	if err := c.SendSoundboardSound(ctx, "50", "1", ""); err != nil {
		t.Fatal(err)
	}
	if body := srv.Requests()[len(srv.Requests())-1].Body; body != `{"sound_id":"1"}` {
		t.Errorf("sent %s", body)
	}
	if played := srv.PlayedSounds("50"); len(played) != 2 || played[0] != s.ID {
		t.Errorf("played %v", played)
	}
	if err := c.DeleteSoundboardSound(ctx, "3", s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SoundboardSound(ctx, "3", s.ID); fluxer.ErrorCode(err) != fluxer.CodeUnknownSoundboardSound {
		t.Errorf("got %v", err)
	}
}
