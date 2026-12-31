package fluxer_test

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/invaliduser231/fluxer-go"
)

func TestPoll(t *testing.T) {
	srv, c := setup(t)
	ctx := context.Background()
	poll := &fluxer.NewPoll{Question: fluxer.PollQuestion{Text: "Food?"}, Duration: 2, ResultsVisibility: new(0)}
	poll.AddAnswer("Pizza", &fluxer.ReactionEmoji{Name: "\U0001F355"}).AddAnswer("Sushi", nil)
	msg, err := c.SendMessage(ctx, "42", fluxer.MessageSend{Poll: poll, Nonce: "n"})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"poll":{"question":{"text":"Food?"},"answers":[{"poll_media":{"text":"Pizza","emoji":{"name":"` + "\U0001F355" + `"}}},{"poll_media":{"text":"Sushi"}}],"duration":2,"results_visibility":0},"nonce":"n"}`
	if body := srv.Requests()[0].Body; body != want {
		t.Errorf("sent %s", body)
	}
	if msg.Poll.Ended() || msg.Poll.Answers[1].AnswerID != 2 {
		t.Errorf("got %+v", msg.Poll)
	}

	var voters []fluxer.User
	for i := range 130 {
		voters = append(voters, fluxer.User{ID: strconv.Itoa(2000 + i)})
	}
	srv.Vote("42", msg.ID, 1, voters...)
	next := 2000
	for u, err := range c.AllPollVoters(ctx, "42", msg.ID, 1) {
		if err != nil || u.ID != strconv.Itoa(next) {
			t.Fatalf("got %s, want %d, %v", u.ID, next, err)
		}
		next++
	}
	if next != 2130 {
		t.Errorf("stopped at %d", next)
	}
	if page, err := c.PollVoters(ctx, "42", msg.ID, 1, "2100", 5); err != nil || len(page) != 5 || page[0].ID != "2101" {
		t.Errorf("got %+v, %v", page, err)
	}

	ended, err := c.EndPoll(ctx, "42", msg.ID)
	if err != nil || !ended.Poll.Ended() || ended.Poll.Results.TotalVotes != 130 {
		t.Fatalf("got %+v, %v", ended, err)
	}
	if n, ok := ended.Poll.Votes(1); n != 130 || !ok {
		t.Errorf("got %d, %v", n, ok)
	}
	if n, ok := ended.Poll.Votes(2); n != 0 || !ok {
		t.Errorf("got %d, %v", n, ok)
	}
	if _, err := c.EndPoll(ctx, "42", msg.ID); fluxer.ErrorCode(err) != fluxer.CodePollExpired {
		t.Errorf("got %v", err)
	}
}

func TestPollHiddenCounts(t *testing.T) {
	var p fluxer.Poll
	raw := `{"question":{"text":"?"},"answers":[],"expiry":"2099-01-01T00:00:00.000Z","results":{"is_finalized":false,"total_votes":3,"me_answer_ids":[]}}`
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	if _, ok := p.Votes(1); ok || p.Results.MeAnswerIDs == nil {
		t.Errorf("got %+v", p.Results)
	}
	again, err := json.Marshal(p.Results)
	if err != nil || string(again) != `{"is_finalized":false,"total_votes":3,"me_answer_ids":[]}` {
		t.Errorf("got %s, %v", again, err)
	}
}

func TestPollResult(t *testing.T) {
	var m fluxer.Message
	raw := `{"id":"1","type":46,"embeds":[{"type":"poll_result","fields":[
		{"name":"poll_question_text","value":"Food?"},{"name":"victor_answer_votes","value":"3"},{"name":"total_votes","value":"5"},
		{"name":"victor_answer_id","value":"2"},{"name":"victor_answer_text","value":"Sushi"},
		{"name":"victor_answer_emoji_id","value":"77"},{"name":"victor_answer_emoji_name","value":"fish"},{"name":"victor_answer_emoji_animated","value":"true"}]}]}`
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	r, ok := m.PollResult()
	if !ok || r.Question != "Food?" || r.TotalVotes != 5 || r.WinnerID != 2 || r.WinnerVotes != 3 || r.WinnerEmoji.String() != "<a:fish:77>" {
		t.Errorf("got %+v, %v", r, ok)
	}
	m.Embeds[0].Fields = m.Embeds[0].Fields[:3]
	if r, _ = m.PollResult(); r.WinnerID != 0 || r.WinnerEmoji != nil {
		t.Errorf("tie got %+v", r)
	}
	if _, ok := (fluxer.Message{Embeds: []fluxer.Embed{{Type: fluxer.EmbedRich}}}).PollResult(); ok {
		t.Error("ordinary embed read as a poll result")
	}
}
