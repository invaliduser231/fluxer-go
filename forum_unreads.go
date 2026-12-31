package fluxer

import "context"

const opRequestForumUnreads = 28

// ForumUnreadThread is a post in ForumUnreadsRequest. AckMessageID is the newest message already
// read in it.
type ForumUnreadThread struct {
	ThreadID     string `json:"thread_id"`
	AckMessageID string `json:"ack_message_id,omitempty"`
}

// ForumUnreadsRequest is the payload of RequestForumUnreads. Fluxer reads at most 40 threads.
type ForumUnreadsRequest struct {
	GuildID   string              `json:"guild_id"`
	ChannelID string              `json:"channel_id"`
	Threads   []ForumUnreadThread `json:"threads"`
}

// ForumUnread is the number of messages after the acknowledged one in a post, at most 25. Missing is
// set when the request had no valid AckMessageID for it.
type ForumUnread struct {
	ThreadID string `json:"thread_id"`
	Count    int    `json:"count,omitempty"`
	Missing  bool   `json:"missing,omitempty"`
}

// ForumUnreads is the FORUM_UNREADS dispatch, the answer to Session.RequestForumUnreads.
type ForumUnreads struct {
	GuildID   string        `json:"guild_id"`
	ChannelID string        `json:"channel_id"`
	Threads   []ForumUnread `json:"threads"`
}

func (ForumUnreads) EventName() string { return "FORUM_UNREADS" }

func init() { registerEvents(func() Event { return &ForumUnreads{} }) }

// RequestForumUnreads asks how many messages are unread in posts of one forum or media channel.
// Fluxer sends nothing when the bot cannot view the channel, and drops more than five requests in
// five seconds.
func (s *Session) RequestForumUnreads(ctx context.Context, r ForumUnreadsRequest) error {
	return s.Send(ctx, opRequestForumUnreads, r)
}
