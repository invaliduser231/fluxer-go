package fluxertest

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/invaliduser231/fluxer-go"
)

func (s *Server) roleRoutes() {
	withGuild := func(h func(w http.ResponseWriter, r *http.Request, g *fluxer.Guild)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			defer s.mu.Unlock()
			g, ok := s.gs.guilds[r.PathValue("guild")]
			if !ok {
				writeError(w, http.StatusNotFound, fluxer.CodeUnknownGuild, "Unknown guild")
				return
			}
			g.Roles = slices.Clone(g.Roles)
			h(w, r, &g)
			s.gs.guilds[g.ID] = g
		}
	}
	s.Handle("PATCH /v1/guilds/{guild}/roles", withGuild(func(w http.ResponseWriter, r *http.Request, g *fluxer.Guild) {
		var body []fluxer.RolePosition
		_ = json.NewDecoder(r.Body).Decode(&body)
		for _, p := range body {
			for i := range g.Roles {
				if g.Roles[i].ID == p.ID {
					g.Roles[i].Position = p.Position
				}
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	s.Handle("GET /v1/guilds/{guild}/roles/member-counts", withGuild(func(w http.ResponseWriter, r *http.Request, g *fluxer.Guild) {
		counts := map[string]int{}
		for _, role := range g.Roles {
			if role.ID == g.ID {
				continue
			}
			counts[role.ID] = 0
			for _, m := range s.gs.members[g.ID] {
				if slices.Contains(m.Roles, role.ID) {
					counts[role.ID]++
				}
			}
		}
		writeJSON(w, counts)
	}))
	s.Handle("PUT /v1/guilds/{guild}/self-assignable-roles", withGuild(func(w http.ResponseWriter, r *http.Request, g *fluxer.Guild) {
		var body struct {
			Sections []fluxer.SelfAssignableRoleSection `json:"sections"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		for i := range body.Sections {
			if body.Sections[i].ID == "" {
				body.Sections[i].ID = s.newID()
			}
		}
		g.SelfAssignableRoleSections = body.Sections
		writeJSON(w, append([]fluxer.SelfAssignableRoleSection{}, body.Sections...))
	}))
}
