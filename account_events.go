package fluxer

import "time"

// SessionPresence is the status of one gateway session of the bot. SessionID is all for the entry
// that combines every session.
type SessionPresence struct {
	SessionID string `json:"session_id"`
	Status    string `json:"status"`
	AFK       bool   `json:"afk"`
	Mobile    bool   `json:"mobile"`
}

// SessionsReplace is the SESSIONS_REPLACE dispatch with every live session of the bot. It replaces
// Ready.Sessions.
type SessionsReplace []SessionPresence

// MessageAck is the MESSAGE_ACK dispatch. A bot receives it when a call it took part in ends.
type MessageAck struct {
	ChannelID    string `json:"channel_id"`
	MessageID    string `json:"message_id"`
	MentionCount int    `json:"mention_count"`
	Manual       bool   `json:"manual,omitempty"`
	Version      string `json:"version,omitempty"`
	Flags        int    `json:"flags,omitempty"`
}

// ChannelPinsAck is the CHANNEL_PINS_ACK dispatch, sent after the bot marked the pins of a channel
// as seen.
type ChannelPinsAck struct {
	ChannelID string    `json:"channel_id"`
	Timestamp time.Time `json:"timestamp"`
}

// UserPinnedDMsUpdate is the USER_PINNED_DMS_UPDATE dispatch with the IDs of the private channels
// the bot has pinned, in order.
type UserPinnedDMsUpdate []string

// Relationship types for Relationship.Type.
const (
	RelationshipFriend          = 1
	RelationshipBlocked         = 2
	RelationshipIncomingRequest = 3
	RelationshipOutgoingRequest = 4
)

// Relationship links the bot to another user. Only bots that accept friend requests have any.
type Relationship struct {
	ID                        string     `json:"id"`
	Type                      int        `json:"type"`
	User                      *User      `json:"user,omitempty"`
	Since                     *time.Time `json:"since,omitempty"`
	Nickname                  *string    `json:"nickname"`
	ShareVoiceActivity        bool       `json:"share_voice_activity"`
	FriendSharesVoiceActivity bool       `json:"friend_shares_voice_activity"`
}

// RelationshipAdd is the RELATIONSHIP_ADD dispatch.
type RelationshipAdd struct{ Relationship }

// RelationshipUpdate is the RELATIONSHIP_UPDATE dispatch.
type RelationshipUpdate struct{ Relationship }

// RelationshipRemove is the RELATIONSHIP_REMOVE dispatch. ID is the other user.
type RelationshipRemove struct {
	ID string `json:"id"`
}

func (SessionsReplace) EventName() string     { return "SESSIONS_REPLACE" }
func (MessageAck) EventName() string          { return "MESSAGE_ACK" }
func (ChannelPinsAck) EventName() string      { return "CHANNEL_PINS_ACK" }
func (UserPinnedDMsUpdate) EventName() string { return "USER_PINNED_DMS_UPDATE" }
func (RelationshipAdd) EventName() string     { return "RELATIONSHIP_ADD" }
func (RelationshipUpdate) EventName() string  { return "RELATIONSHIP_UPDATE" }
func (RelationshipRemove) EventName() string  { return "RELATIONSHIP_REMOVE" }

func init() {
	registerEvents(
		func() Event { return &SessionsReplace{} }, func() Event { return &MessageAck{} },
		func() Event { return &ChannelPinsAck{} }, func() Event { return &UserPinnedDMsUpdate{} },
		func() Event { return &RelationshipAdd{} }, func() Event { return &RelationshipUpdate{} },
		func() Event { return &RelationshipRemove{} },
	)
}
