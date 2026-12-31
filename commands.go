package fluxer

import (
	"context"
	"encoding/json"
)

const (
	opPresenceUpdate             = 3
	opRequestGuildMembers        = 8
	opLazyRequest                = 14
	opRequestGuildCounts         = 15
	opRequestChannelMemberCounts = 16
	opRequestSoundboardSounds    = 31
)

// Flags for Session.Flags, sent with IDENTIFY. FlagDebounceMessageReactions groups reactions and
// poll votes into the ADD_MANY and REMOVE_MANY events. FlagGuildVisits makes the session receive
// the guilds the account is visiting without being a member. FlagStageVoiceStates sends the voice
// state of every stage member instead of the stage count and audience list events, while the
// instance has the Fluxer voice server on; Ready.StageVoiceStates confirms it. Bots always have
// thread and stage support, so FlagChannelThreads and FlagStageChannels change nothing for them.
const (
	FlagDebounceMessageReactions = 1 << 1
	FlagChannelThreads           = 1 << 2
	FlagGuildVisits              = 1 << 3
	FlagStageChannels            = 1 << 4
	FlagFavorites                = 1 << 5
	FlagStageVoiceStates         = 1 << 6
)

// Presence status values for StatusUpdate and Presence.
const (
	StatusOnline    = "online"
	StatusIdle      = "idle"
	StatusDND       = "dnd"
	StatusInvisible = "invisible"
	StatusOffline   = "offline"
)

const maxRequestGuildMembersUserIDs = 100

// StatusUpdate is the presence the bot sends with UpdateStatus or Session.Presence. A nil
// CustomStatus keeps the current custom status unless ClearCustomStatus is set.
type StatusUpdate struct {
	Status            string        `json:"status"`
	AFK               bool          `json:"afk"`
	Mobile            bool          `json:"mobile"`
	CustomStatus      *CustomStatus `json:"custom_status,omitempty"`
	ClearCustomStatus bool          `json:"-"`
}

// MarshalJSON sends custom_status as null when ClearCustomStatus is set.
func (s StatusUpdate) MarshalJSON() ([]byte, error) {
	type plain StatusUpdate
	if !s.ClearCustomStatus {
		return json.Marshal(plain(s))
	}
	return encodeEdit(plain(s), []string{"custom_status"})
}

// RequestMembers is the payload of RequestGuildMembers. Fluxer answers with GUILD_MEMBERS_CHUNK
// dispatches that carry the same Nonce of at most 32 bytes. UserIDs selects those members, otherwise
// Query matches the start of display names and Limit goes up to 100. Without all three Fluxer sends
// the full member list, which a bot can request once per guild in 30 seconds.
type RequestMembers struct {
	GuildID   string   `json:"guild_id"`
	Query     string   `json:"query,omitempty"`
	Limit     int      `json:"limit"`
	UserIDs   []string `json:"user_ids,omitempty"`
	Presences bool     `json:"presences,omitempty"`
	Nonce     string   `json:"nonce,omitempty"`
}

// GuildSubscription is what the session subscribes to in one guild through Subscribe. Nil fields are
// left out of the request and keep their earlier value. An empty slice clears a list, and an empty
// range list for a channel ends its member or audience list.
type GuildSubscription struct {
	Active *bool `json:"active,omitempty"`
	// Sync asks for a GuildSync. Fluxer sends one per session and guild; a SyncNonce that differs
	// from the last one makes it send another.
	Sync      *bool `json:"sync,omitempty"`
	SyncNonce int64 `json:"sync_nonce,omitempty"`
	Typing    *bool `json:"typing,omitempty"`
	// MemberListChannels maps channel IDs to member list index ranges of up to 100 positions,
	// answered with GuildMemberListUpdate. A session has one member list at a time.
	MemberListChannels map[string][][2]int `json:"member_list_channels,omitzero"`
	// MemberListOps set to MemberListOrdered asks for single changes instead of whole ranges. It
	// applies to the MemberListChannels in the same request, and Fluxer ignores it in guilds where
	// it is not switched on.
	MemberListOps int `json:"member_list_ops,omitempty"`
	// Members lists up to 1,000 users whose presences the session receives.
	Members []string `json:"members,omitzero"`
	// FocusedChannelIDs lists the two channels or public threads the session receives messages for
	// in a guild it is only visiting.
	FocusedChannelIDs []string `json:"focused_channel_id,omitzero"`
	// StageAudience maps one stage channel ID to up to three audience list ranges, answered with
	// StageAudienceListUpdate. The bot has to be in the stage or be able to moderate it.
	StageAudience map[string][][2]int `json:"stage_audience,omitzero"`
	// StageWatch lists up to two stage channels whose voice states the session receives in a large
	// guild. Bots receive them without it.
	StageWatch []string `json:"stage_watch,omitzero"`
	// Threads subscribes to events and messages of every thread the session can view.
	Threads *bool `json:"threads,omitempty"`
	// ThreadMemberLists names up to 10 threads whose member lists arrive as ThreadMemberListUpdate.
	ThreadMemberLists []string `json:"thread_member_lists,omitzero"`
}

func (s *Session) setLive(conn *wire) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.live = conn
}

// Send writes a gateway command with opcode op and payload d on the live connection. It returns
// ErrNotConnected until the session has received READY or RESUMED, and again while it reconnects or
// identifies after INVALID_SESSION. A command over 16,384 bytes fails with ErrCommandTooLarge.
// Fluxer closes a connection that sends more than 600 commands in a minute.
func (s *Session) Send(ctx context.Context, op int, d any) error {
	s.mu.Lock()
	conn := s.live
	s.mu.Unlock()
	if conn == nil {
		return ErrNotConnected
	}
	return s.send(ctx, conn, op, d)
}

// UpdateStatus changes the bot's presence.
func (s *Session) UpdateStatus(ctx context.Context, st StatusUpdate) error {
	return s.Send(ctx, opPresenceUpdate, st)
}

// RequestGuildMembers asks for members of one guild. Only the first 100 UserIDs are sent and the
// rest are dropped.
func (s *Session) RequestGuildMembers(ctx context.Context, r RequestMembers) error {
	if len(r.UserIDs) > maxRequestGuildMembersUserIDs {
		r.UserIDs = r.UserIDs[:maxRequestGuildMembersUserIDs]
	}
	return s.Send(ctx, opRequestGuildMembers, r)
}

// Subscribe sends a lazy guild request with subscriptions keyed by guild ID.
func (s *Session) Subscribe(ctx context.Context, subscriptions map[string]GuildSubscription) error {
	return s.Send(ctx, opLazyRequest, map[string]any{"subscriptions": subscriptions})
}

// RequestGuildCounts asks for the member and online counts of the given guilds. The answer arrives
// as GUILD_COUNTS_UPDATE. An empty nonce is left out.
func (s *Session) RequestGuildCounts(ctx context.Context, guildIDs []string, nonce string) error {
	d := map[string]any{"guild_ids": guildIDs}
	if nonce != "" {
		d["nonce"] = nonce
	}
	return s.Send(ctx, opRequestGuildCounts, d)
}

// RequestChannelMemberCounts asks for the member and online counts of channels in one guild. The
// answer arrives as CHANNEL_MEMBER_COUNTS_UPDATE. An empty nonce is left out.
func (s *Session) RequestChannelMemberCounts(ctx context.Context, guildID string, channelIDs []string, nonce string) error {
	d := map[string]any{"guild_id": guildID, "channel_ids": channelIDs}
	if nonce != "" {
		d["nonce"] = nonce
	}
	return s.Send(ctx, opRequestChannelMemberCounts, d)
}

// RequestSoundboardSounds asks for the soundboard sounds of the given guilds. Each guild the bot is a
// member of answers with a SoundboardSounds event. While the instance has the soundboard off, Fluxer
// closes the connection with 4001 instead and the session resumes.
func (s *Session) RequestSoundboardSounds(ctx context.Context, guildIDs []string) error {
	return s.Send(ctx, opRequestSoundboardSounds, map[string]any{"guild_ids": guildIDs})
}
