package fluxer

import (
	"context"
	"net/http"
	"time"
)

// Channel types and channel flags. The Channel* and Thread* type values are used in
// Channel.Type; the ChannelFlag* values are bits in Channel.Flags.
const (
	ChannelText                  = 0
	ChannelDM                    = 1
	ChannelVoice                 = 2
	ChannelGroupDM               = 3
	ChannelCategory              = 4
	ChannelAnnouncement          = 5
	ThreadAnnouncement           = 10
	ThreadPublic                 = 11
	ThreadPrivate                = 12
	ChannelStage                 = 13
	ChannelForum                 = 15
	ChannelMedia                 = 16
	ChannelLink                  = 998
	ChannelPersonalNotes         = 999
	ChannelFlagPinned            = 1 << 1
	ChannelFlagRequireTag        = 1 << 4
	ChannelFlagHideMediaDownload = 1 << 15
)

// Forum settings for Channel.DefaultForumLayout, Channel.DefaultSortOrder and
// Channel.DefaultTagSetting.
const (
	ForumLayoutDefault      = 0
	ForumLayoutList         = 1
	ForumLayoutGrid         = 2
	ForumSortLatestActivity = 0
	ForumSortCreationTime   = 1
	TagsMatchSome           = "match_some"
	TagsMatchAll            = "match_all"
)

// Auto archive durations in minutes for threads and
// Channel.DefaultAutoArchiveDuration.
const (
	ArchiveAfterHour      = 60
	ArchiveAfterDay       = 1440
	ArchiveAfterThreeDays = 4320
	ArchiveAfterWeek      = 10080
)

// Content warning levels for Channel.ContentWarningLevel and
// Guild.ContentWarningLevel. ContentWarningInherit takes the setting of the
// category or guild.
const (
	ContentWarningInherit = 0
	ContentWarningShow    = 1
)

// Overwrite types for Overwrite.Type.
const (
	OverwriteRole   = 0
	OverwriteMember = 1
)

// Channel is a guild channel, thread, DM or group DM. The thread fields at the end are
// only set for threads and forum channels. NSFW is the effective value, NSFWOverride the
// channel's own setting, nil when it inherits. VoiceConnectionLimit caps the voice
// connections per user and RTCP2P makes calls connect participants directly.
// ModeratorsSeeAnonymousVotes is copied to new anonymous polls, see Poll.ModeratorsSeeVotes.
// Nicks holds the nicknames in a group DM. TotalMessageSent counts every message ever sent in a
// thread, while MessageCount drops deleted ones. MemberIDsPreview lists the latest
// members of a forum post.
type Channel struct {
	ID                          string            `json:"id"`
	GuildID                     string            `json:"guild_id,omitempty"`
	Type                        int               `json:"type"`
	Name                        string            `json:"name,omitempty"`
	Topic                       string            `json:"topic,omitempty"`
	URL                         string            `json:"url,omitempty"`
	Icon                        string            `json:"icon,omitempty"`
	OwnerID                     string            `json:"owner_id,omitempty"`
	Position                    int               `json:"position,omitempty"`
	ParentID                    string            `json:"parent_id,omitempty"`
	Bitrate                     int               `json:"bitrate,omitempty"`
	UserLimit                   int               `json:"user_limit,omitempty"`
	VoiceConnectionLimit        int               `json:"voice_connection_limit,omitempty"`
	RTCRegion                   string            `json:"rtc_region,omitempty"`
	RTCP2P                      bool              `json:"rtc_p2p,omitempty"`
	ModeratorsSeeAnonymousVotes bool              `json:"moderators_see_anonymous_votes,omitempty"`
	LastMessageID               string            `json:"last_message_id,omitempty"`
	LastPinTimestamp            *time.Time        `json:"last_pin_timestamp,omitempty"`
	PermissionOverwrites        []Overwrite       `json:"permission_overwrites,omitempty"`
	Recipients                  []User            `json:"recipients,omitempty"`
	Nicks                       map[string]string `json:"nicks,omitempty"`
	NSFW                        bool              `json:"nsfw,omitempty"`
	NSFWOverride                *bool             `json:"nsfw_override,omitempty"`
	ContentWarningLevel         int               `json:"content_warning_level,omitempty"`
	ContentWarningText          string            `json:"content_warning_text,omitempty"`
	RateLimitPerUser            int               `json:"rate_limit_per_user,omitempty"`
	Flags                       int               `json:"flags,omitempty"`

	ThreadMetadata                *ThreadMetadata  `json:"thread_metadata,omitempty"`
	AppliedTags                   []string         `json:"applied_tags,omitempty"`
	MessageCount                  int              `json:"message_count,omitempty"`
	TotalMessageSent              int              `json:"total_message_sent,omitempty"`
	MemberCount                   int              `json:"member_count,omitempty"`
	MemberIDsPreview              []string         `json:"member_ids_preview,omitempty"`
	Member                        *ThreadMember    `json:"member,omitempty"`
	DefaultAutoArchiveDuration    int              `json:"default_auto_archive_duration,omitempty"`
	DefaultThreadRateLimitPerUser int              `json:"default_thread_rate_limit_per_user,omitempty"`
	AvailableTags                 []ForumTag       `json:"available_tags,omitempty"`
	DefaultReactionEmoji          *DefaultReaction `json:"default_reaction_emoji,omitempty"`
	DefaultSortOrder              *int             `json:"default_sort_order,omitempty"`
	DefaultForumLayout            int              `json:"default_forum_layout,omitempty"`
	DefaultTagSetting             string           `json:"default_tag_setting,omitempty"`
}

// IsThread reports whether the channel is an announcement, public or private thread.
func (c Channel) IsThread() bool {
	return c.Type == ThreadAnnouncement || c.Type == ThreadPublic || c.Type == ThreadPrivate
}

// IsPrivate reports whether the channel is a DM, a group DM or the personal notes channel.
func (c Channel) IsPrivate() bool {
	return c.Type == ChannelDM || c.Type == ChannelGroupDM || c.Type == ChannelPersonalNotes
}

// IsVoice reports whether members can connect to the channel, as in a voice or stage channel.
func (c Channel) IsVoice() bool { return c.Type == ChannelVoice || c.Type == ChannelStage }

// Mention returns the <#id> mention string for the channel.
func (c Channel) Mention() string { return "<#" + c.ID + ">" }

// Overwrite is a permission overwrite on a channel. Type is OverwriteRole or
// OverwriteMember, and ID is the role or user it applies to.
type Overwrite struct {
	ID    string      `json:"id"`
	Type  int         `json:"type"`
	Allow Permissions `json:"allow"`
	Deny  Permissions `json:"deny"`
}

// ThreadMetadata holds the archive and lock state of a thread.
type ThreadMetadata struct {
	Archived            bool      `json:"archived"`
	AutoArchiveDuration int       `json:"auto_archive_duration,omitempty"`
	ArchiveTimestamp    time.Time `json:"archive_timestamp,omitzero"`
	Locked              bool      `json:"locked"`
	Invitable           bool      `json:"invitable,omitempty"`
	CreateTimestamp     time.Time `json:"create_timestamp,omitzero"`
}

// Thread member flags for ThreadMember.Flags. At most one of the notification flags is set.
const (
	ThreadMemberInteracted   = 1 << 0
	ThreadMemberAllMessages  = 1 << 1
	ThreadMemberOnlyMentions = 1 << 2
	ThreadMemberNoMessages   = 1 << 3
)

// ThreadMember is a user's membership in a thread. Muted and MuteConfig are only set for
// the current user.
type ThreadMember struct {
	ID            string      `json:"id,omitempty"`
	UserID        string      `json:"user_id,omitempty"`
	JoinTimestamp time.Time   `json:"join_timestamp,omitzero"`
	Flags         int         `json:"flags"`
	Muted         bool        `json:"muted,omitempty"`
	MuteConfig    *MuteConfig `json:"mute_config,omitempty"`
	Member        *Member     `json:"member,omitempty"`
}

// MuteConfig says until when a thread is muted, nil EndTime meaning until unmuted, and
// the duration in seconds that was picked.
type MuteConfig struct {
	EndTime            *time.Time `json:"end_time"`
	SelectedTimeWindow int        `json:"selected_time_window"`
}

// ForumTag is a tag that can be applied to posts in a forum channel. The emoji is set
// either by EmojiID for a custom emoji or by EmojiName for a Unicode one.
type ForumTag struct {
	ID        string `json:"id,omitempty"`
	Name      string `json:"name"`
	Moderated bool   `json:"moderated"`
	EmojiID   string `json:"emoji_id,omitempty"`
	EmojiName string `json:"emoji_name,omitempty"`
}

// DefaultReaction is the emoji shown as a reaction button on new forum posts, given
// either as a custom EmojiID or a Unicode EmojiName.
type DefaultReaction struct {
	EmojiID   string `json:"emoji_id,omitempty"`
	EmojiName string `json:"emoji_name,omitempty"`
}

// NewChannel is the request body for CreateChannel. Name and Type are always sent;
// zero values of the other fields are omitted. The Default* fields, AvailableTags and
// DefaultReactionEmoji set up a forum or media channel.
type NewChannel struct {
	Name                          string           `json:"name"`
	Type                          int              `json:"type"`
	Topic                         string           `json:"topic,omitempty"`
	URL                           string           `json:"url,omitempty"`
	ParentID                      string           `json:"parent_id,omitempty"`
	Bitrate                       int              `json:"bitrate,omitempty"`
	UserLimit                     int              `json:"user_limit,omitempty"`
	VoiceConnectionLimit          int              `json:"voice_connection_limit,omitempty"`
	RateLimitPerUser              int              `json:"rate_limit_per_user,omitempty"`
	NSFW                          bool             `json:"nsfw,omitempty"`
	NSFWOverride                  *bool            `json:"nsfw_override,omitempty"`
	ContentWarningLevel           int              `json:"content_warning_level,omitempty"`
	ContentWarningText            string           `json:"content_warning_text,omitempty"`
	PermissionOverwrites          []Overwrite      `json:"permission_overwrites,omitempty"`
	Flags                         int              `json:"flags,omitempty"`
	DefaultAutoArchiveDuration    int              `json:"default_auto_archive_duration,omitempty"`
	DefaultThreadRateLimitPerUser int              `json:"default_thread_rate_limit_per_user,omitempty"`
	AvailableTags                 []ForumTag       `json:"available_tags,omitempty"`
	DefaultReactionEmoji          *DefaultReaction `json:"default_reaction_emoji,omitempty"`
	DefaultSortOrder              *int             `json:"default_sort_order,omitempty"`
	DefaultForumLayout            int              `json:"default_forum_layout,omitempty"`
	DefaultTagSetting             string           `json:"default_tag_setting,omitempty"`
}

// ChannelEdit holds the fields to change on a channel or thread. Only non-nil fields are
// sent. Archived, Locked, Invitable, AutoArchiveDuration and AppliedTags apply to threads,
// Icon, OwnerID and Nicks to group DMs. Icon is a data URI.
//
// A pointer to an empty string clears a text field. Null lists the JSON names of other fields
// to reset, for example "rtc_region" for an automatic voice region, "nsfw_override" to inherit
// the setting or "parent_id" to move the channel out of its category.
type ChannelEdit struct {
	Name                          *string            `json:"name,omitempty"`
	Type                          *int               `json:"type,omitempty"`
	Topic                         *string            `json:"topic,omitempty"`
	URL                           *string            `json:"url,omitempty"`
	ParentID                      *string            `json:"parent_id,omitempty"`
	Bitrate                       *int               `json:"bitrate,omitempty"`
	UserLimit                     *int               `json:"user_limit,omitempty"`
	VoiceConnectionLimit          *int               `json:"voice_connection_limit,omitempty"`
	RTCRegion                     *string            `json:"rtc_region,omitempty"`
	RTCP2P                        *bool              `json:"rtc_p2p,omitempty"`
	ModeratorsSeeAnonymousVotes   *bool              `json:"moderators_see_anonymous_votes,omitempty"`
	RateLimitPerUser              *int               `json:"rate_limit_per_user,omitempty"`
	NSFW                          *bool              `json:"nsfw,omitempty"`
	NSFWOverride                  *bool              `json:"nsfw_override,omitempty"`
	ContentWarningLevel           *int               `json:"content_warning_level,omitempty"`
	ContentWarningText            *string            `json:"content_warning_text,omitempty"`
	PermissionOverwrites          *[]Overwrite       `json:"permission_overwrites,omitempty"`
	Flags                         *int               `json:"flags,omitempty"`
	Icon                          *string            `json:"icon,omitempty"`
	OwnerID                       *string            `json:"owner_id,omitempty"`
	Nicks                         *map[string]string `json:"nicks,omitempty"`
	DefaultAutoArchiveDuration    *int               `json:"default_auto_archive_duration,omitempty"`
	DefaultThreadRateLimitPerUser *int               `json:"default_thread_rate_limit_per_user,omitempty"`
	AvailableTags                 *[]ForumTag        `json:"available_tags,omitempty"`
	DefaultReactionEmoji          *DefaultReaction   `json:"default_reaction_emoji,omitempty"`
	DefaultSortOrder              *int               `json:"default_sort_order,omitempty"`
	DefaultForumLayout            *int               `json:"default_forum_layout,omitempty"`
	DefaultTagSetting             *string            `json:"default_tag_setting,omitempty"`
	Archived                      *bool              `json:"archived,omitempty"`
	Locked                        *bool              `json:"locked,omitempty"`
	Invitable                     *bool              `json:"invitable,omitempty"`
	AutoArchiveDuration           *int               `json:"auto_archive_duration,omitempty"`
	AppliedTags                   *[]string          `json:"applied_tags,omitempty"`
	Null                          []string           `json:"-"`
}

// MarshalJSON encodes the edit with the fields in Null set to null.
func (e ChannelEdit) MarshalJSON() ([]byte, error) {
	type plain ChannelEdit
	return encodeEdit(plain(e), e.Null)
}

// ChannelPosition moves one channel in ModifyChannelPositions. PrecedingSiblingID places it
// directly after that channel, as an alternative to Position. Nil pointer fields are not sent;
// a pointer to an empty ParentID moves the channel out of its category.
type ChannelPosition struct {
	ID                 string  `json:"id"`
	Position           *int    `json:"position,omitempty"`
	ParentID           *string `json:"parent_id,omitempty"`
	PrecedingSiblingID *string `json:"preceding_sibling_id,omitempty"`
	LockPermissions    bool    `json:"lock_permissions,omitempty"`
}

// FollowedChannel is the result of FollowChannel: the target channel and the webhook
// created in it.
type FollowedChannel struct {
	ChannelID string `json:"channel_id"`
	WebhookID string `json:"webhook_id"`
}

// SlowmodeState describes the slowmode for the current user in a channel.
// NextSendAllowedAt is nil when the server does not report a wait.
type SlowmodeState struct {
	RateLimitPerUser  int        `json:"rate_limit_per_user"`
	RetryAfterMS      int        `json:"retry_after_ms"`
	NextSendAllowedAt *time.Time `json:"next_send_allowed_at,omitempty"`
	CanBypass         bool       `json:"can_bypass"`
}

func channelPath(channelID string) string { return "/channels/" + channelID }

// Channel fetches a channel by ID.
func (c *Client) Channel(ctx context.Context, channelID string) (*Channel, error) {
	var ch Channel
	return &ch, c.Do(ctx, http.MethodGet, channelPath(channelID), nil, &ch)
}

// ModifyChannel applies e to a channel and returns the updated channel.
func (c *Client) ModifyChannel(ctx context.Context, channelID string, e ChannelEdit) (*Channel, error) {
	var ch Channel
	return &ch, c.Do(ctx, http.MethodPatch, channelPath(channelID), e, &ch)
}

// DeleteChannel deletes a guild channel or thread, closes a DM or leaves a group DM.
// LeaveChannel does the same with options for private channels.
func (c *Client) DeleteChannel(ctx context.Context, channelID string) error {
	return c.LeaveChannel(ctx, channelID, LeaveOptions{})
}

// GuildChannels lists the channels of a guild.
func (c *Client) GuildChannels(ctx context.Context, guildID string) ([]Channel, error) {
	var chs []Channel
	return chs, c.Do(ctx, http.MethodGet, guildPath(guildID)+"/channels", nil, &chs)
}

// CreateChannel creates a channel in a guild.
func (c *Client) CreateChannel(ctx context.Context, guildID string, ch NewChannel) (*Channel, error) {
	var out Channel
	return &out, c.Do(ctx, http.MethodPost, guildPath(guildID)+"/channels", ch, &out)
}

// ModifyChannelPositions reorders or moves several guild channels in one request.
func (c *Client) ModifyChannelPositions(ctx context.Context, guildID string, positions []ChannelPosition) error {
	return c.Do(ctx, http.MethodPatch, guildPath(guildID)+"/channels", positions, nil)
}

// SetPermission creates or replaces the permission overwrite o.ID on a channel.
func (c *Client) SetPermission(ctx context.Context, channelID string, o Overwrite) error {
	body := map[string]any{"type": o.Type, "allow": o.Allow, "deny": o.Deny}
	return c.Do(ctx, http.MethodPut, channelPath(channelID)+"/permissions/"+o.ID, body, nil)
}

// DeletePermission removes the overwrite for a role or user from a channel.
func (c *Client) DeletePermission(ctx context.Context, channelID, overwriteID string) error {
	return c.Do(ctx, http.MethodDelete, channelPath(channelID)+"/permissions/"+overwriteID, nil, nil)
}

// CreateDM opens a DM channel with a user (POST /users/@me/channels).
func (c *Client) CreateDM(ctx context.Context, userID string) (*Channel, error) {
	var ch Channel
	return &ch, c.Do(ctx, http.MethodPost, "/users/@me/channels", map[string]string{"recipient_id": userID}, &ch)
}

// PrivateChannels lists the DM and group DM channels of the current user.
func (c *Client) PrivateChannels(ctx context.Context) ([]Channel, error) {
	var chs []Channel
	return chs, c.Do(ctx, http.MethodGet, "/users/@me/channels", nil, &chs)
}

// FollowChannel follows the announcement channel channelID, so its crossposted messages
// are delivered to targetChannelID through a webhook.
func (c *Client) FollowChannel(ctx context.Context, channelID, targetChannelID string) (*FollowedChannel, error) {
	var f FollowedChannel
	return &f, c.Do(ctx, http.MethodPost, channelPath(channelID)+"/followers", map[string]string{"webhook_channel_id": targetChannelID}, &f)
}

// Slowmode fetches the current user's slowmode state in a channel.
func (c *Client) Slowmode(ctx context.Context, channelID string) (*SlowmodeState, error) {
	var st SlowmodeState
	return &st, c.Do(ctx, http.MethodGet, channelPath(channelID)+"/slowmode", nil, &st)
}
