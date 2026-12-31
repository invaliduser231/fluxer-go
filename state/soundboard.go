package state

import (
	"context"
	"strings"

	"github.com/invaliduser231/fluxer-go"
)

func (c *Cache) applySoundboard(e fluxer.Event) {
	switch e := e.(type) {
	case *fluxer.GuildUpdate:
		if e.Soundboard != nil {
			c.setSoundboard(e.ID, *e.Soundboard)
		}
	case *fluxer.GuildSoundboardSoundCreate:
		c.putSounds(e.GuildID, e.SoundboardSound)
	case *fluxer.GuildSoundboardSoundUpdate:
		c.putSounds(e.GuildID, e.SoundboardSound)
	case *fluxer.GuildSoundboardSoundDelete:
		c.setSoundboard(e.GuildID, true)
		c.store.SoundboardSounds().Delete(e.GuildID, e.SoundID)
	case *fluxer.GuildSoundboardSoundsUpdate:
		c.putSounds(e.GuildID, e.Sounds...)
	case *fluxer.SoundboardSounds:
		c.store.SoundboardSounds().DeleteGroup(e.GuildID)
		if len(e.Sounds) > 0 {
			c.putSounds(e.GuildID, e.Sounds...)
		}
	}
}

func (c *Cache) setSoundboard(guildID string, on bool) {
	if rec, ok := c.store.Guilds().Get("", guildID); ok && rec.Soundboard != on {
		rec.Soundboard = on
		c.putRecord(guildID, rec)
	}
	if !on {
		c.store.SoundboardSounds().DeleteGroup(guildID)
	}
}

func (c *Cache) putSounds(guildID string, sounds ...fluxer.SoundboardSound) {
	c.setSoundboard(guildID, true)
	if !c.flags.Has(FlagSoundboard) {
		return
	}
	for _, s := range sounds {
		s.GuildID = guildID
		c.store.SoundboardSounds().Put(guildID, s.ID, s)
	}
}

// SoundboardEnabled reports whether a cached guild has a soundboard.
func (c *Cache) SoundboardEnabled(guildID string) bool {
	rec, ok := c.store.Guilds().Get("", guildID)
	return ok && rec.Soundboard
}

// SoundboardSound returns a cached soundboard sound.
func (c *Cache) SoundboardSound(guildID, soundID string) (fluxer.SoundboardSound, bool) {
	return c.store.SoundboardSounds().Get(guildID, soundID)
}

// SoundboardSounds returns the guild's cached soundboard sounds sorted by ID.
func (c *Cache) SoundboardSounds(guildID string) []fluxer.SoundboardSound {
	return sortedByID(c.store.SoundboardSounds().Group(guildID), func(s fluxer.SoundboardSound) string { return s.ID })
}

// SoundboardSoundByName returns the sound with the lowest ID whose name matches, ignoring case.
func (c *Cache) SoundboardSoundByName(guildID, name string) (fluxer.SoundboardSound, bool) {
	for _, s := range c.SoundboardSounds(guildID) {
		if strings.EqualFold(s.Name, name) {
			return s, true
		}
	}
	return fluxer.SoundboardSound{}, false
}

// SoundboardSounds returns the guild's soundboard sounds. Any cached sound of the guild counts as a
// hit, and only a guild without cached sounds is fetched.
func (r *Resolver) SoundboardSounds(ctx context.Context, guildID string) ([]fluxer.SoundboardSound, error) {
	if sounds := r.Cache.SoundboardSounds(guildID); len(sounds) > 0 {
		r.Cache.hit()
		return sounds, nil
	}
	r.Cache.miss()
	return once(ctx, r, "sounds:"+guildID, func() ([]fluxer.SoundboardSound, error) {
		sounds, err := r.Client.SoundboardSounds(ctx, guildID)
		if err != nil || len(sounds) == 0 {
			return nil, err
		}
		unlock := r.Cache.lock(guildID)
		r.Cache.putSounds(guildID, sounds...)
		unlock()
		return sounds, nil
	})
}
