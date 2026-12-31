package fluxertest

import (
	"cmp"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/invaliduser231/fluxer-go"
)

type pollKey struct{ channel, message string }

// Vote records votes for a poll answer and updates the counts of the message, without
// dispatching an event. Users who already voted for the answer are skipped.
func (s *Server) Vote(channelID, messageID string, answerID int, users ...fluxer.User) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := pollKey{channelID, messageID}
	if s.rs.votes[key] == nil {
		s.rs.votes[key] = map[int][]fluxer.User{}
	}
	voters := s.rs.votes[key][answerID]
	for _, u := range users {
		if !slices.ContainsFunc(voters, func(old fluxer.User) bool { return old.ID == u.ID }) {
			voters = append(voters, u)
		}
	}
	slices.SortFunc(voters, func(a, b fluxer.User) int { return compareIDs(a.ID, b.ID) })
	s.rs.votes[key][answerID] = voters
	if m := s.message(channelID, messageID); m != nil && m.Poll != nil {
		m.Poll = withResults(m.Poll, s.rs.votes[key], false)
	}
}

// message returns a stored message. The caller holds s.mu.
func (s *Server) message(channelID, id string) *fluxer.Message {
	i := slices.IndexFunc(s.messages[channelID], func(m fluxer.Message) bool { return m.ID == id })
	if i < 0 {
		return nil
	}
	return &s.messages[channelID][i]
}

func newPoll(p *fluxer.NewPoll, at time.Time) *fluxer.Poll {
	if p == nil {
		return nil
	}
	poll := fluxer.Poll{
		Question: p.Question, Expiry: at.Add(time.Duration(cmp.Or(p.Duration, 24)) * time.Hour),
		AllowMultiselect: p.AllowMultiselect, AnonymousVoting: p.AnonymousVoting,
		LayoutType: fluxer.PollLayoutDefault, Results: &fluxer.PollResults{AnswerCounts: []fluxer.PollAnswerCount{}},
	}
	if p.ResultsVisibility != nil {
		poll.ResultsVisibility = *p.ResultsVisibility
	} else if p.AnonymousVoting {
		poll.ResultsVisibility = fluxer.PollResultsAfterEnd
	}
	for i, a := range p.Answers {
		poll.Answers = append(poll.Answers, fluxer.PollAnswer{AnswerID: i + 1, Media: a.Media})
	}
	return &poll
}

func withResults(p *fluxer.Poll, votes map[int][]fluxer.User, final bool) *fluxer.Poll {
	poll := *p
	poll.Results = &fluxer.PollResults{Finalized: final, AnswerCounts: []fluxer.PollAnswerCount{}}
	for _, a := range p.Answers {
		if n := len(votes[a.AnswerID]); n > 0 {
			poll.Results.TotalVotes += n
			poll.Results.AnswerCounts = append(poll.Results.AnswerCounts, fluxer.PollAnswerCount{ID: a.AnswerID, Count: n, MeVoted: new(false)})
		}
	}
	return &poll
}

func (s *Server) pollRoutes() {
	s.rs.votes = map[pollKey]map[int][]fluxer.User{}
	withPoll := func(h func(w http.ResponseWriter, r *http.Request, m *fluxer.Message, votes map[int][]fluxer.User)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			defer s.mu.Unlock()
			key := pollKey{r.PathValue("channel"), r.PathValue("message")}
			m := s.message(key.channel, key.message)
			switch {
			case m == nil:
				writeError(w, http.StatusNotFound, fluxer.CodeUnknownMessage, "Unknown message")
			case m.Poll == nil:
				writeError(w, http.StatusBadRequest, fluxer.CodeNotAPollMessage, "This message does not have a poll")
			default:
				h(w, r, m, s.rs.votes[key])
			}
		}
	}
	s.Handle("GET /v1/channels/{channel}/polls/{message}/answers/{answer}", withPoll(func(w http.ResponseWriter, r *http.Request, m *fluxer.Message, votes map[int][]fluxer.User) {
		answer, _ := strconv.Atoi(r.PathValue("answer"))
		if !slices.ContainsFunc(m.Poll.Answers, func(a fluxer.PollAnswer) bool { return a.AnswerID == answer }) {
			writeError(w, http.StatusNotFound, fluxer.CodeUnknownPollAnswer, "Unknown poll answer")
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		out, after := []fluxer.User{}, r.URL.Query().Get("after")
		for _, u := range votes[answer] {
			if (after == "" || compareIDs(u.ID, after) > 0) && len(out) < cmp.Or(limit, 25) {
				out = append(out, u)
			}
		}
		writeJSON(w, map[string]any{"users": out})
	}))
	s.Handle("POST /v1/channels/{channel}/polls/{message}/expire", withPoll(func(w http.ResponseWriter, r *http.Request, m *fluxer.Message, votes map[int][]fluxer.User) {
		switch {
		case m.Author.ID != s.User.ID:
			writeError(w, http.StatusForbidden, fluxer.CodeCannotEndOtherUsersPoll, "Only the author can end this poll")
		case m.Poll.Ended():
			writeError(w, http.StatusBadRequest, fluxer.CodePollExpired, "This poll has ended")
		default:
			m.Poll = withResults(m.Poll, votes, true)
			m.Poll.Expiry = time.Now().UTC()
			writeJSON(w, m)
		}
	}))
}
