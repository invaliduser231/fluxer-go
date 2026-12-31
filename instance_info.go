package fluxer

import (
	"cmp"
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// InstanceNotice is a message from the admins of an instance, for example about planned
// maintenance. Nil times mean that it is shown at once or without an end.
type InstanceNotice struct {
	ID       string     `json:"id"`
	Message  string     `json:"message"`
	URL      string     `json:"url,omitempty"`
	StartsAt *time.Time `json:"starts_at,omitempty"`
	EndsAt   *time.Time `json:"ends_at,omitempty"`
}

// GuildBadge is a custom badge that the admins of an instance give to guilds, see
// Guild.BadgeIDs. Badges are shown in ascending Position.
type GuildBadge struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	AssetURL    string `json:"asset_url"`
	Href        string `json:"href,omitempty"`
	Position    string `json:"position,omitempty"`
}

// GuildBadgePage is one page of guild badges. Next is the cursor of the next page and empty on
// the last one. Version changes whenever a badge of the instance changes.
type GuildBadgePage struct {
	Version string       `json:"version"`
	Badges  []GuildBadge `json:"badges"`
	Next    string       `json:"next,omitempty"`
}

// GuildBadges looks up guild badges of the instance by ID, at most 100 at once. Unknown IDs are
// left out.
func (c *Client) GuildBadges(ctx context.Context, ids []string) ([]GuildBadge, error) {
	var p GuildBadgePage
	path := withQuery("/instance/badges", url.Values{"ids": {strings.Join(ids, ",")}})
	err := c.Do(ctx, http.MethodGet, path, nil, &p)
	return p.Badges, err
}

// GuildBadgesPage lists all guild badges of the instance page by page. An empty after starts with
// the first one, and a limit of zero or less uses the server default.
func (c *Client) GuildBadgesPage(ctx context.Context, after string, limit int) (*GuildBadgePage, error) {
	var p GuildBadgePage
	return &p, c.Do(ctx, http.MethodGet, "/instance/badges"+afterQuery(after, limit), nil, &p)
}

// Limit keys for Limits.Limit that matter to bots. Sizes are in bytes.
const (
	LimitAttachmentSize         = "max_attachment_file_size"
	LimitBotAttachmentSize      = "max_bot_attachment_file_size"
	LimitAttachmentsPerMessage  = "max_attachments_per_message"
	LimitEmbedsPerMessage       = "max_embeds_per_message"
	LimitMessageLength          = "max_message_length"
	LimitReactionsPerMessage    = "max_reactions_per_message"
	LimitVoiceMessageDuration   = "max_voice_message_duration"
	LimitPollQuestionLength     = "max_poll_question_length"
	LimitPollAnswers            = "max_poll_answers"
	LimitPollAnswerLength       = "max_poll_answer_length"
	LimitPollDurationHours      = "max_poll_duration_hours"
	LimitGuildChannels          = "max_guild_channels"
	LimitChannelsPerCategory    = "max_channels_per_category"
	LimitGuildRoles             = "max_guild_roles"
	LimitGuildEmojis            = "max_guild_emojis"
	LimitGuildStickers          = "max_guild_stickers"
	LimitGuildSoundboardSounds  = "max_guild_soundboard_sounds"
	LimitMoreSoundboardSounds   = "max_guild_soundboard_sounds_more"
	LimitGuildInvites           = "max_guild_invites"
	LimitGuildMembers           = "max_guild_members"
	LimitWebhooksPerChannel     = "max_webhooks_per_channel"
	LimitWebhooksPerGuild       = "max_webhooks_per_guild"
	LimitEmojiSize              = "emoji_max_size"
	LimitStickerSize            = "sticker_max_size"
	LimitAvatarSize             = "avatar_max_size"
	LimitBioLength              = "max_bio_length"
	LimitGroupDMRecipients      = "max_group_dm_recipients"
	LimitUsersPerReaction       = "max_users_per_message_reaction"
	LimitGuilds                 = "max_guilds"
	LimitPollVotesPerAnswer     = "max_poll_votes_per_answer"
	LimitPrivateChannelsPerUser = "max_private_channels_per_user"
)

// Limits holds the limit rules of an instance. Traits are the account traits the rules may refer
// to. Rules only list values that differ from the defaults of the Fluxer release, and DefaultsHash
// changes with those.
type Limits struct {
	Version      int         `json:"version"`
	Traits       []string    `json:"traitDefinitions"`
	Rules        []LimitRule `json:"rules"`
	DefaultsHash string      `json:"defaultsHash"`
}

// LimitRule sets limits for accounts with all Traits in guilds with all GuildFeatures of its
// filter. Overrides is keyed by limit key.
type LimitRule struct {
	ID        string           `json:"id"`
	Filters   LimitFilters     `json:"filters,omitzero"`
	Overrides map[string]int64 `json:"overrides"`
}

// LimitFilters says when a LimitRule applies. Empty lists always match.
type LimitFilters struct {
	Traits        []string `json:"traits,omitempty"`
	GuildFeatures []string `json:"guildFeatures,omitempty"`
}

// Limit works out a limit for an account with the given traits in a guild with the given
// features. The instance does not publish its defaults, so fallback has to be the default of the
// limit. Bots usually have no traits. A bot's uploads are capped by the lower of
// LimitAttachmentSize and LimitBotAttachmentSize, which defaults to 50 MiB.
func (l Limits) Limit(key string, fallback int64, traits, features []string) int64 {
	rules := slices.Clone(l.Rules)
	slices.SortStableFunc(rules, func(a, b LimitRule) int { return cmp.Compare(a.Filters.size(), b.Filters.size()) })
	limit := fallback
	for _, r := range rules {
		if !containsAll(traits, r.Filters.Traits) || !containsAll(features, r.Filters.GuildFeatures) {
			continue
		}
		value, ok := r.Overrides[key]
		if !ok || value < 0 {
			value = fallback
		}
		if r.Filters.size() == 0 {
			limit = value
		} else {
			limit = max(limit, value)
		}
	}
	return limit
}

func (f LimitFilters) size() int { return len(f.Traits) + len(f.GuildFeatures) }

func containsAll(have, want []string) bool {
	return !slices.ContainsFunc(want, func(s string) bool { return !slices.Contains(have, s) })
}
