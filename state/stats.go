package state

import "sync/atomic"

// Stats is a snapshot of how many entries each table of a cache holds.
type Stats struct {
	Guilds      int
	Channels    int
	Roles       int
	Members     int
	Users       int
	Presences   int
	VoiceStates int
	Messages    int
	Emojis      int
	Stickers    int
	// SoundboardSounds, StageInstances and StageCounts count the entries of those tables.
	SoundboardSounds int
	StageInstances   int
	StageCounts      int
	// Hits counts Resolver lookups that were answered from the cache.
	Hits uint64
	// Misses counts Resolver lookups that went to the API.
	Misses uint64
}

type counters struct {
	hits   atomic.Uint64
	misses atomic.Uint64
}

func (c *Cache) hit()  { c.counters.hits.Add(1) }
func (c *Cache) miss() { c.counters.misses.Add(1) }

func count[V any](t Table[V]) int {
	n := 0
	for g := range t.Groups() {
		n += t.Len(g)
	}
	return n
}

// Stats counts the entries in every table of the store. It walks all groups, which
// can be slow with a remote store.
func (c *Cache) Stats() Stats {
	s := c.store
	return Stats{
		Guilds:      count(s.Guilds()),
		Channels:    count(s.Channels()),
		Roles:       count(s.Roles()),
		Members:     count(s.Members()),
		Users:       count(s.Users()),
		Presences:   count(s.Presences()),
		VoiceStates: count(s.VoiceStates()),
		Messages:    count(s.Messages()),
		Emojis:      count(s.Emojis()),
		Stickers:    count(s.Stickers()),

		SoundboardSounds: count(s.SoundboardSounds()),
		StageInstances:   count(s.StageInstances()),
		StageCounts:      count(s.StageCounts()),

		Hits:   c.counters.hits.Load(),
		Misses: c.counters.misses.Load(),
	}
}
