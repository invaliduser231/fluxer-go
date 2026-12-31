package state_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/invaliduser231/fluxer-go"
	"github.com/invaliduser231/fluxer-go/state"
)

func results(m fluxer.Message) string {
	r := m.Poll.Results
	out := fmt.Sprint(r.TotalVotes, ":")
	for _, n := range r.AnswerCounts {
		out += fmt.Sprintf(" %d=%d", n.ID, n.Count)
	}
	return out
}

func TestPollVotes(t *testing.T) {
	c := setup(t)
	c.Handle("MESSAGE_CREATE", json.RawMessage(`{"id":"70","channel_id":"30","guild_id":"3","author":{"id":"7"},
		"poll":{"question":{"text":"q"},"answers":[{"answer_id":1},{"answer_id":2}],"results":{"total_votes":1,"answer_counts":[{"id":1,"count":1}]}}}`))
	var olds []string
	state.OnChange(c, func(old *fluxer.Message, _ *fluxer.MessagePollVoteAdd) {
		if old != nil {
			olds = append(olds, results(*old))
		}
	})
	expect := func(want string) {
		t.Helper()
		if m, _ := c.Message("30", "70"); results(m) != want {
			t.Errorf("got %q, want %q", results(m), want)
		}
	}
	vote := func(answer int) fluxer.MessagePollVoteAdd {
		return fluxer.MessagePollVoteAdd{PollVote: fluxer.PollVote{UserID: "8", AnswerID: answer}, ChannelID: "30", MessageID: "70", GuildID: "3"}
	}
	before, _ := c.Message("30", "70")
	feed(t, c, "MESSAGE_POLL_VOTE_ADD", vote(1))
	expect("2: 1=2")
	feed(t, c, "MESSAGE_POLL_VOTE_ADD", vote(2))
	expect("3: 1=2 2=1")
	feed(t, c, "MESSAGE_POLL_VOTE_ADD", vote(0))
	expect("4: 1=2 2=1")
	feed(t, c, "MESSAGE_POLL_VOTE_REMOVE_MANY", fluxer.MessagePollVoteRemoveMany{ChannelID: "30", MessageID: "70", GuildID: "3", Votes: []fluxer.PollVote{{AnswerID: 2}, {}}})
	expect("2: 1=2")
	feed(t, c, "MESSAGE_POLL_VOTE_ADD_MANY", fluxer.MessagePollVoteAddMany{ChannelID: "30", MessageID: "70", GuildID: "3", Votes: []fluxer.PollVote{{AnswerID: 2}, {AnswerID: 2}}})
	expect("4: 1=2 2=2")
	feed(t, c, "MESSAGE_POLL_VOTE_REMOVE", fluxer.MessagePollVoteRemove{PollVote: fluxer.PollVote{AnswerID: 1}, ChannelID: "30", MessageID: "70", GuildID: "3"})
	expect("3: 1=1 2=2")
	if len(olds) != 3 || olds[0] != "1: 1=1" || olds[1] != "2: 1=2" || results(before) != "1: 1=1" {
		t.Errorf("old values %q, first copy %q", olds, results(before))
	}
	feed(t, c, "MESSAGE_POLL_VOTE_ADD", fluxer.MessagePollVoteAdd{ChannelID: "30", MessageID: "404"})
}

func TestReadersKeepTheirCopy(t *testing.T) {
	c := setup(t)
	c.Handle("MESSAGE_CREATE", json.RawMessage(`{"id":"70","channel_id":"30","guild_id":"3","author":{"id":"7"},
		"reactions":[{"emoji":{"name":"x"},"count":1},{"emoji":{"name":"y"},"count":1}]}`))
	c.Handle("CHANNEL_CREATE", json.RawMessage(`{"id":"91","type":3,"recipients":[{"id":"7"},{"id":"8"}]}`))
	m, _ := c.Message("30", "70")
	ch, _ := c.Channel("91")
	x := fluxer.ReactionEmoji{Name: "x"}
	feed(t, c, "MESSAGE_REACTION_ADD", fluxer.MessageReactionAdd{UserID: "8", ChannelID: "30", MessageID: "70", GuildID: "3", Emoji: x})
	feed(t, c, "MESSAGE_REACTION_REMOVE_EMOJI", fluxer.MessageReactionRemoveEmoji{ChannelID: "30", MessageID: "70", GuildID: "3", Emoji: x})
	feed(t, c, "CHANNEL_RECIPIENT_REMOVE", fluxer.ChannelRecipientRemove{ChannelID: "91", User: fluxer.User{ID: "7"}})
	if len(m.Reactions) != 2 || m.Reactions[0].Emoji.Name != "x" || m.Reactions[0].Count != 1 || m.Reactions[1].Emoji.Name != "y" {
		t.Errorf("reactions changed to %+v", m.Reactions)
	}
	if ch.Recipients[0].ID != "7" || ch.Recipients[1].ID != "8" {
		t.Errorf("recipients changed to %+v", ch.Recipients)
	}
}
