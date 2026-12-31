package fluxertest

import (
	"net/http"

	"github.com/invaliduser231/fluxer-go"
)

// SetExperiment sets the assignment the server reports for an experiment.
func (s *Server) SetExperiment(name string, e fluxer.Experiment) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rs.experiments[name] = e
}

func (s *Server) experimentRoutes() {
	s.rs.experiments = map[string]fluxer.Experiment{}
	s.Handle("GET /v1/experiments", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		writeJSON(w, fluxer.Experiments{PollInterval: 300, PollJitter: 15, Assignments: s.rs.experiments})
	})
}
