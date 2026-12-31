package state

import (
	"slices"
	"sync"

	"github.com/invaliduser231/fluxer-go"
)

// Change describes an event that a cache has applied.
type Change struct {
	// Event is the applied event.
	Event fluxer.Event
	// Old is the cached value from before the event. It is a pointer such as
	// *fluxer.Channel or *fluxer.Message for update, delete, reaction and poll vote
	// events, and that pointer is nil when nothing was cached. MessageDeleteBulk gives
	// the cached []fluxer.Message, and events with all emojis, stickers or soundboard
	// sounds of a guild give the previous slice. Old is nil for events that have no
	// previous value.
	Old any
}

type listeners struct {
	mu   sync.RWMutex
	next int
	fns  []listener
}

type listener struct {
	id int
	fn func(Change)
}

// OnChange registers fn to run after each event, once the cache has applied it and
// released its lock. Handlers run on the goroutine that called Apply. The returned
// function removes the handler.
func (c *Cache) OnChange(fn func(Change)) func() {
	l := &c.listeners
	l.mu.Lock()
	defer l.mu.Unlock()
	l.next++
	id := l.next
	l.fns = append(l.fns, listener{id: id, fn: fn})
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.fns = slices.DeleteFunc(l.fns, func(x listener) bool { return x.id == id })
	}
}

// OnChange registers fn for events of type P. old is Change.Old converted to O, or
// the zero value of O if the types do not match. With a pointer type such as
// *fluxer.Channel for O, fn receives nil when nothing was cached.
func OnChange[E any, P interface {
	*E
	fluxer.Event
}, O any](c *Cache, fn func(old O, e P)) func() {
	return c.OnChange(func(ch Change) {
		e, ok := ch.Event.(P)
		if !ok {
			return
		}
		old, _ := ch.Old.(O)
		fn(old, e)
	})
}

func (c *Cache) notify(ch Change) {
	l := &c.listeners
	l.mu.RLock()
	fns := slices.Clone(l.fns)
	l.mu.RUnlock()
	for _, x := range fns {
		x.fn(ch)
	}
}

func (c *Cache) hasListeners() bool {
	l := &c.listeners
	l.mu.RLock()
	defer l.mu.RUnlock()
	return len(l.fns) > 0
}

func ptr[T any](v T, ok bool) *T {
	if !ok {
		return nil
	}
	return &v
}

func (c *Cache) before(e fluxer.Event) any {
	s := c.store
	switch e := e.(type) {
	case *fluxer.GuildUpdate:
		g, ok := c.Guild(e.ID)
		return ptr(g, ok)
	case *fluxer.GuildDelete:
		g, ok := c.Guild(e.ID)
		return ptr(g, ok)
	case *fluxer.ChannelUpdate:
		return ptr(c.channel(e.ID))
	case *fluxer.ChannelDelete:
		return ptr(c.channel(e.ID))
	case *fluxer.ThreadUpdate:
		return ptr(c.channel(e.ID))
	case *fluxer.ThreadDelete:
		return ptr(c.channel(e.ID))
	case *fluxer.GuildRoleUpdate:
		return ptr(s.Roles().Get(e.GuildID, e.Role.ID))
	case *fluxer.GuildRoleDelete:
		return ptr(s.Roles().Get(e.GuildID, e.RoleID))
	case *fluxer.GuildMemberUpdate:
		if e.User == nil {
			return (*fluxer.Member)(nil)
		}
		return ptr(c.Member(e.GuildID, e.User.ID))
	case *fluxer.GuildMemberRemove:
		return ptr(c.Member(e.GuildID, e.User.ID))
	case *fluxer.MessageUpdate:
		return ptr(s.Messages().Get(e.ChannelID, e.ID))
	case *fluxer.MessageDelete:
		return ptr(s.Messages().Get(e.ChannelID, e.ID))
	case *fluxer.MessageDeleteBulk:
		var out []fluxer.Message
		for _, id := range e.IDs {
			if m, ok := s.Messages().Get(e.ChannelID, id); ok {
				out = append(out, m)
			}
		}
		return out
	case *fluxer.MessageReactionAdd:
		return ptr(s.Messages().Get(e.ChannelID, e.MessageID))
	case *fluxer.MessageReactionAddMany:
		return ptr(s.Messages().Get(e.ChannelID, e.MessageID))
	case *fluxer.MessagePollVoteAdd:
		return ptr(s.Messages().Get(e.ChannelID, e.MessageID))
	case *fluxer.MessagePollVoteRemove:
		return ptr(s.Messages().Get(e.ChannelID, e.MessageID))
	case *fluxer.MessagePollVoteAddMany:
		return ptr(s.Messages().Get(e.ChannelID, e.MessageID))
	case *fluxer.MessagePollVoteRemoveMany:
		return ptr(s.Messages().Get(e.ChannelID, e.MessageID))
	case *fluxer.MessageReactionRemove:
		return ptr(s.Messages().Get(e.ChannelID, e.MessageID))
	case *fluxer.MessageReactionRemoveAll:
		return ptr(s.Messages().Get(e.ChannelID, e.MessageID))
	case *fluxer.MessageReactionRemoveEmoji:
		return ptr(s.Messages().Get(e.ChannelID, e.MessageID))
	case *fluxer.VoiceStateUpdate:
		return ptr(s.VoiceStates().Get(e.GuildID, voiceKey(e.VoiceState)))
	case *fluxer.PresenceUpdate:
		return ptr(s.Presences().Get(e.GuildID, e.User.ID))
	case *fluxer.GuildEmojisUpdate:
		return sortedByID(s.Emojis().Group(e.GuildID), func(x fluxer.Emoji) string { return x.ID })
	case *fluxer.GuildStickersUpdate:
		return sortedByID(s.Stickers().Group(e.GuildID), func(x fluxer.Sticker) string { return x.ID })
	case *fluxer.GuildSoundboardSoundUpdate:
		return ptr(s.SoundboardSounds().Get(e.GuildID, e.ID))
	case *fluxer.GuildSoundboardSoundDelete:
		return ptr(s.SoundboardSounds().Get(e.GuildID, e.SoundID))
	case *fluxer.GuildSoundboardSoundsUpdate:
		return c.SoundboardSounds(e.GuildID)
	case *fluxer.SoundboardSounds:
		return c.SoundboardSounds(e.GuildID)
	case *fluxer.StageInstanceUpdate:
		return ptr(c.StageInstance(e.GuildID, e.ChannelID))
	case *fluxer.StageInstanceDelete:
		return ptr(c.StageInstance(e.GuildID, e.ChannelID))
	case *fluxer.StageCountsUpdate:
		return ptr(c.StageCounts(e.GuildID, e.ChannelID))
	case *fluxer.UserUpdate:
		return ptr(s.Users().Get("", e.ID))
	}
	return nil
}
