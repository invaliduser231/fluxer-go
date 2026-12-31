package fluxer

import (
	"context"
	"net/http"
)

// Names of experiments in Experiments.Assignments.
const (
	ExperimentChannelThreads      = "channel_threads"
	ExperimentFluxerVoice         = "fluxer_voice"
	ExperimentGuildVisits         = "guild_visits"
	ExperimentPolls               = "polls"
	ExperimentSelfAssignableRoles = "self_assignable_roles"
	ExperimentVoiceP2P            = "voice_p2p"
)

// Experiments says which features that are still being rolled out the current user has.
// Assignments is keyed by experiment name, and an experiment that is missing is off. The result
// can change, so ask again after PollInterval seconds, give or take PollJitter percent.
type Experiments struct {
	PollInterval int                   `json:"poll_interval_seconds"`
	PollJitter   int                   `json:"poll_jitter_percent"`
	Assignments  map[string]Experiment `json:"assignments"`
}

// Experiment is the assignment of one experiment. ExperimentEnabled reports whether it runs on
// the instance at all. The fields after it belong to one experiment each: Active and
// ConfigVersion to ExperimentChannelThreads, MaxParticipants to ExperimentVoiceP2P and Soundboard
// to ExperimentFluxerVoice.
type Experiment struct {
	Enabled           bool `json:"enabled"`
	ExperimentEnabled bool `json:"experiment_enabled,omitempty"`
	Active            bool `json:"active,omitempty"`
	ConfigVersion     int  `json:"config_version,omitempty"`
	MaxParticipants   int  `json:"max_participants,omitempty"`
	Soundboard        bool `json:"soundboard,omitempty"`
}

// On reports whether the current user has the feature behind the named experiment.
func (e Experiments) On(name string) bool {
	a := e.Assignments[name]
	return a.Enabled || a.Active
}

// Experiments fetches the experiment assignments of the current user.
func (c *Client) Experiments(ctx context.Context) (*Experiments, error) {
	var e Experiments
	return &e, c.Do(ctx, http.MethodGet, "/experiments", nil, &e)
}
