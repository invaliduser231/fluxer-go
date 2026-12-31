package fluxer

// PollVote is one vote for a poll answer. UserID is empty on an anonymous poll. Both fields are
// empty while Poll.ResultsVisibility hides the counts, so only the total number of votes changes.
type PollVote struct {
	UserID   string `json:"user_id,omitempty"`
	AnswerID int    `json:"answer_id,omitempty"`
}

// MessagePollVoteAdd is the MESSAGE_POLL_VOTE_ADD dispatch. SessionID is only set in private
// channels and names the voter's session.
type MessagePollVoteAdd struct {
	PollVote
	ChannelID string `json:"channel_id"`
	MessageID string `json:"message_id"`
	GuildID   string `json:"guild_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
}

// MessagePollVoteRemove is the MESSAGE_POLL_VOTE_REMOVE dispatch.
type MessagePollVoteRemove struct {
	PollVote
	ChannelID string `json:"channel_id"`
	MessageID string `json:"message_id"`
	GuildID   string `json:"guild_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
}

// MessagePollVoteAddMany is the MESSAGE_POLL_VOTE_ADD_MANY dispatch with the votes on one message
// that Fluxer held back in a large guild. Only sessions with FlagDebounceMessageReactions get it.
type MessagePollVoteAddMany struct {
	ChannelID string     `json:"channel_id"`
	MessageID string     `json:"message_id"`
	GuildID   string     `json:"guild_id,omitempty"`
	Votes     []PollVote `json:"votes"`
}

// MessagePollVoteRemoveMany is the MESSAGE_POLL_VOTE_REMOVE_MANY dispatch, the counterpart of
// MessagePollVoteAddMany for removed votes.
type MessagePollVoteRemoveMany struct {
	ChannelID string     `json:"channel_id"`
	MessageID string     `json:"message_id"`
	GuildID   string     `json:"guild_id,omitempty"`
	Votes     []PollVote `json:"votes"`
}

func (MessagePollVoteAdd) EventName() string        { return "MESSAGE_POLL_VOTE_ADD" }
func (MessagePollVoteRemove) EventName() string     { return "MESSAGE_POLL_VOTE_REMOVE" }
func (MessagePollVoteAddMany) EventName() string    { return "MESSAGE_POLL_VOTE_ADD_MANY" }
func (MessagePollVoteRemoveMany) EventName() string { return "MESSAGE_POLL_VOTE_REMOVE_MANY" }

func init() {
	registerEvents(
		func() Event { return &MessagePollVoteAdd{} }, func() Event { return &MessagePollVoteRemove{} },
		func() Event { return &MessagePollVoteAddMany{} }, func() Event { return &MessagePollVoteRemoveMany{} },
	)
}
