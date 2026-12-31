package state

import (
	"context"
	"slices"

	"github.com/invaliduser231/fluxer-go"
)

func (c *Cache) applyStage(e fluxer.Event) {
	switch e := e.(type) {
	case *fluxer.Ready:
		c.allStageStates.Store(e.StageVoiceStates)
	case *fluxer.StageInstanceCreate:
		c.putStage(e.GuildID, e.StageInstance)
	case *fluxer.StageInstanceUpdate:
		c.putStage(e.GuildID, e.StageInstance)
	case *fluxer.StageInstanceDelete:
		c.store.StageInstances().Delete(e.GuildID, e.ChannelID)
	case *fluxer.StageCountsUpdate:
		c.putStageCounts(e.GuildID, e.StageCounts)
	case *fluxer.PassiveUpdates:
		c.putStageCounts(e.GuildID, e.StageCounts...)
	case *fluxer.StageVoiceStatesSync:
		self := c.Self().ID
		for key, v := range c.store.VoiceStates().Group(e.GuildID) {
			if v.ChannelID == e.ChannelID && v.UserID != self {
				c.store.VoiceStates().Delete(e.GuildID, key)
			}
		}
		for _, v := range e.VoiceStates {
			c.putVoice(e.GuildID, v)
		}
	case *fluxer.ChannelDelete:
		c.store.StageInstances().Delete(e.GuildID, e.ID)
		c.store.StageCounts().Delete(e.GuildID, e.ID)
	}
}

func (c *Cache) putStage(guildID string, st fluxer.StageInstance) {
	if c.flags.Has(FlagStages) {
		st.GuildID = guildID
		c.store.StageInstances().Put(guildID, st.ChannelID, st)
	}
}

func (c *Cache) putStageCounts(guildID string, counts ...fluxer.StageCounts) {
	if !c.flags.Has(FlagStages) {
		return
	}
	for _, n := range counts {
		c.store.StageCounts().Put(guildID, n.ChannelID, n)
	}
}

// Fluxer announces that someone moved to the audience of a stage but not that they left it later,
// so a stored state would never go away.
func (c *Cache) silentAudience(v fluxer.VoiceState) bool {
	if !v.Suppress || v.RequestToSpeakTimestamp != nil || c.allStageStates.Load() || v.UserID == c.Self().ID {
		return false
	}
	ch, ok := c.channel(v.ChannelID)
	return ok && ch.Type == fluxer.ChannelStage
}

// StageInstance returns the live stage of a stage channel.
func (c *Cache) StageInstance(guildID, channelID string) (fluxer.StageInstance, bool) {
	return c.store.StageInstances().Get(guildID, channelID)
}

// StageInstances returns the guild's live stages sorted by ID.
func (c *Cache) StageInstances(guildID string) []fluxer.StageInstance {
	return sortedByID(c.store.StageInstances().Group(guildID), func(st fluxer.StageInstance) string { return st.ID })
}

// StageCounts returns the last known number of speakers, listeners and raised hands of a stage
// channel. A session with FlagStageVoiceStates gets no counts.
func (c *Cache) StageCounts(guildID, channelID string) (fluxer.StageCounts, bool) {
	return c.store.StageCounts().Get(guildID, channelID)
}

// StageSpeakers returns the voice states of the speakers in a stage channel, sorted by user ID.
func (c *Cache) StageSpeakers(guildID, channelID string) []fluxer.VoiceState {
	return slices.DeleteFunc(c.VoiceStates(guildID), func(v fluxer.VoiceState) bool {
		return v.ChannelID != channelID || v.Suppress || v.RequestToSpeakTimestamp != nil
	})
}

// StageRequests returns the voice states of the audience members with a raised hand, oldest first.
// Fluxer sends them only to stage moderators.
func (c *Cache) StageRequests(guildID, channelID string) []fluxer.VoiceState {
	out := slices.DeleteFunc(c.VoiceStates(guildID), func(v fluxer.VoiceState) bool {
		return v.ChannelID != channelID || !v.Suppress || v.RequestToSpeakTimestamp == nil
	})
	slices.SortStableFunc(out, func(a, b fluxer.VoiceState) int {
		return a.RequestToSpeakTimestamp.Compare(*b.RequestToSpeakTimestamp)
	})
	return out
}

// StageInstance returns the live stage of a stage channel from the cache or fetches it.
func (r *Resolver) StageInstance(ctx context.Context, guildID, channelID string) (fluxer.StageInstance, error) {
	if st, ok := r.Cache.StageInstance(guildID, channelID); ok {
		r.Cache.hit()
		return st, nil
	}
	r.Cache.miss()
	return once(ctx, r, "stage:"+channelID, func() (fluxer.StageInstance, error) {
		st, err := r.Client.StageInstance(ctx, channelID)
		if err != nil {
			return fluxer.StageInstance{}, err
		}
		unlock := r.Cache.lock(guildID)
		r.Cache.putStage(guildID, *st)
		unlock()
		return *st, nil
	})
}
