package fluxer

import (
	"context"
	"net/http"
)

// Privacy levels for StageInstance.PrivacyLevel. Fluxer only accepts StageGuildOnly.
const (
	StagePublic    = 1
	StageGuildOnly = 2
)

// StageInstance is a live stage in a ChannelStage channel. GuildScheduledEventID is always
// empty for now.
type StageInstance struct {
	ID                    string `json:"id"`
	GuildID               string `json:"guild_id"`
	ChannelID             string `json:"channel_id"`
	Topic                 string `json:"topic"`
	PrivacyLevel          int    `json:"privacy_level"`
	DiscoverableDisabled  bool   `json:"discoverable_disabled"`
	GuildScheduledEventID string `json:"guild_scheduled_event_id,omitempty"`
}

// NewStageInstance is the body for CreateStageInstance. SendStartNotification mentions
// everyone who can view the channel in the start message and needs PermMentionEveryone.
type NewStageInstance struct {
	ChannelID             string `json:"channel_id"`
	Topic                 string `json:"topic"`
	PrivacyLevel          int    `json:"privacy_level,omitempty"`
	SendStartNotification bool   `json:"send_start_notification,omitempty"`
	GuildScheduledEventID string `json:"guild_scheduled_event_id,omitempty"`
}

// StageInstanceEdit holds the fields to change on a live stage. Only non-nil fields are sent.
type StageInstanceEdit struct {
	Topic        *string `json:"topic,omitempty"`
	PrivacyLevel *int    `json:"privacy_level,omitempty"`
}

// ModeratesStage reports whether a member with permissions p in a stage channel can start, change
// and end stages there.
func (p Permissions) ModeratesStage() bool {
	return p.Has(PermAdministrator) || p.Has(PermModerateStage) || p.Has(PermManageChannels|PermMuteMembers|PermMoveMembers)
}

func stagePath(channelID string) string { return "/stage-instances/" + channelID }

// StageInstance fetches the live stage of a stage channel.
func (c *Client) StageInstance(ctx context.Context, channelID string) (*StageInstance, error) {
	var s StageInstance
	return &s, c.Do(ctx, http.MethodGet, stagePath(channelID), nil, &s)
}

// CreateStageInstance starts a stage in a stage channel.
func (c *Client) CreateStageInstance(ctx context.Context, s NewStageInstance) (*StageInstance, error) {
	var out StageInstance
	return &out, c.Do(ctx, http.MethodPost, "/stage-instances", s, &out)
}

// ModifyStageInstance applies e to the live stage of a channel.
func (c *Client) ModifyStageInstance(ctx context.Context, channelID string, e StageInstanceEdit) (*StageInstance, error) {
	var out StageInstance
	return &out, c.Do(ctx, http.MethodPatch, stagePath(channelID), e, &out)
}

// DeleteStageInstance ends the live stage of a channel. All speakers move to the audience.
// With disconnectAll set, everyone is disconnected as well.
func (c *Client) DeleteStageInstance(ctx context.Context, channelID string, disconnectAll bool) error {
	path := stagePath(channelID)
	if disconnectAll {
		path += "?disconnect_all=true"
	}
	return c.Do(ctx, http.MethodDelete, path, nil, nil)
}
