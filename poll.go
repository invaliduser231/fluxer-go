package fluxer

import (
	"context"
	"iter"
	"net/http"
	"strconv"
	"time"
)

// Result visibilities for Poll.ResultsVisibility and NewPoll.ResultsVisibility. They
// decide when a user sees the vote counts; Poll.Results.TotalVotes is always visible.
const (
	PollResultsAlways      = 0
	PollResultsAfterVoting = 1
	PollResultsAfterEnd    = 2
)

// PollLayoutDefault is the only value of Poll.LayoutType.
const PollLayoutDefault = 1

// Poll is the poll of a message. Voting ends at Expiry. On an anonymous poll nobody sees who
// voted, except members with PermSeeVotesOnAnonymousPolls while ModeratorsSeeVotes is true.
type Poll struct {
	Question           PollQuestion `json:"question"`
	Answers            []PollAnswer `json:"answers"`
	Expiry             time.Time    `json:"expiry"`
	AllowMultiselect   bool         `json:"allow_multiselect"`
	AnonymousVoting    bool         `json:"anonymous_voting"`
	ModeratorsSeeVotes bool         `json:"moderators_see_votes"`
	ResultsVisibility  int          `json:"results_visibility"`
	LayoutType         int          `json:"layout_type"`
	Results            *PollResults `json:"results,omitempty"`
}

// PollQuestion is the question of a poll.
type PollQuestion struct {
	Text string `json:"text"`
}

// PollAnswer is one answer of a poll. The server numbers answers from 1 in the order they
// were sent and ignores an AnswerID in NewPoll.
type PollAnswer struct {
	AnswerID int       `json:"answer_id,omitempty"`
	Media    PollMedia `json:"poll_media"`
}

// PollMedia is the text and the optional emoji of a poll answer. When sending a poll, a
// custom emoji only needs its ID.
type PollMedia struct {
	Text  string         `json:"text"`
	Emoji *ReactionEmoji `json:"emoji,omitempty"`
}

// PollResults holds the vote counts of a poll. AnswerCounts lists the answers with votes and
// is nil while Poll.ResultsVisibility hides the counts; MeAnswerIDs is only set in that case
// and lists the current user's votes. The counts are final once Finalized is true.
type PollResults struct {
	Finalized    bool              `json:"is_finalized"`
	TotalVotes   int               `json:"total_votes"`
	AnswerCounts []PollAnswerCount `json:"answer_counts,omitzero"`
	MeAnswerIDs  []int             `json:"me_answer_ids,omitzero"`
}

// PollAnswerCount is the number of votes for one answer. MeVoted is nil in gateway events.
type PollAnswerCount struct {
	ID      int   `json:"id"`
	Count   int   `json:"count"`
	MeVoted *bool `json:"me_voted,omitempty"`
}

// NewPoll is the poll of a new message, see MessageSend.Poll. Duration is in hours and
// defaults to 24. A nil ResultsVisibility uses PollResultsAfterEnd for an anonymous poll and
// PollResultsAlways otherwise.
type NewPoll struct {
	Question          PollQuestion `json:"question"`
	Answers           []PollAnswer `json:"answers"`
	Duration          int          `json:"duration,omitempty"`
	AllowMultiselect  bool         `json:"allow_multiselect,omitempty"`
	AnonymousVoting   bool         `json:"anonymous_voting,omitempty"`
	ResultsVisibility *int         `json:"results_visibility,omitempty"`
	LayoutType        int          `json:"layout_type,omitempty"`
}

// AddAnswer appends an answer to the poll and returns p. emoji may be nil.
func (p *NewPoll) AddAnswer(text string, emoji *ReactionEmoji) *NewPoll {
	p.Answers = append(p.Answers, PollAnswer{Media: PollMedia{Text: text, Emoji: emoji}})
	return p
}

// Ended reports whether voting on the poll is over.
func (p Poll) Ended() bool {
	return p.Results != nil && p.Results.Finalized || !p.Expiry.After(time.Now())
}

// Votes returns the number of votes for an answer. ok is false while the counts are hidden.
func (p Poll) Votes(answerID int) (count int, ok bool) {
	if p.Results == nil || p.Results.AnswerCounts == nil {
		return 0, false
	}
	for _, a := range p.Results.AnswerCounts {
		if a.ID == answerID {
			return a.Count, true
		}
	}
	return 0, true
}

// PollResult is the outcome announced by a MessagePollResult message. The Winner fields
// other than WinnerVotes are empty when no single answer has the most votes.
type PollResult struct {
	Question    string
	TotalVotes  int
	WinnerID    int
	WinnerText  string
	WinnerVotes int
	WinnerEmoji *ReactionEmoji
}

// PollResult reads the outcome from a MessagePollResult message, whose MessageReference
// points at the message with the poll. ok is false for any other message.
func (m Message) PollResult() (result PollResult, ok bool) {
	for _, e := range m.Embeds {
		if e.Type != EmbedPollResult {
			continue
		}
		var emoji ReactionEmoji
		for _, f := range e.Fields {
			n, _ := strconv.Atoi(f.Value)
			switch f.Name {
			case "poll_question_text":
				result.Question = f.Value
			case "total_votes":
				result.TotalVotes = n
			case "victor_answer_votes":
				result.WinnerVotes = n
			case "victor_answer_id":
				result.WinnerID = n
			case "victor_answer_text":
				result.WinnerText = f.Value
			case "victor_answer_emoji_id":
				emoji.ID = f.Value
			case "victor_answer_emoji_name":
				emoji.Name = f.Value
			case "victor_answer_emoji_animated":
				animated := f.Value == "true"
				emoji.Animated = &animated
			}
		}
		if emoji.ID != "" || emoji.Name != "" {
			result.WinnerEmoji = &emoji
		}
		return result, true
	}
	return PollResult{}, false
}

func pollPath(channelID, messageID string) string {
	return channelPath(channelID) + "/polls/" + messageID
}

// PollVoters lists users who voted for a poll answer, ordered by ID, after the user ID in
// after. An empty after and a limit of zero or less leave paging to the server.
func (c *Client) PollVoters(ctx context.Context, channelID, messageID string, answerID int, after string, limit int) ([]User, error) {
	var r struct {
		Users []User `json:"users"`
	}
	path := pollPath(channelID, messageID) + "/answers/" + strconv.Itoa(answerID) + afterQuery(after, limit)
	err := c.Do(ctx, http.MethodGet, path, nil, &r)
	return r.Users, err
}

// AllPollVoters iterates over every user who voted for a poll answer, fetching 100 at a
// time. Iteration ends after a short page or after yielding the first error.
func (c *Client) AllPollVoters(ctx context.Context, channelID, messageID string, answerID int) iter.Seq2[User, error] {
	return paginate(100, "", userID, func(after string, limit int) ([]User, error) {
		return c.PollVoters(ctx, channelID, messageID, answerID, after, limit)
	})
}

// EndPoll ends a poll the current user sent and returns the updated message. The final
// counts and the MessagePollResult message follow a few seconds later.
func (c *Client) EndPoll(ctx context.Context, channelID, messageID string) (*Message, error) {
	var msg Message
	return &msg, c.Do(ctx, http.MethodPost, pollPath(channelID, messageID)+"/expire", nil, &msg)
}
