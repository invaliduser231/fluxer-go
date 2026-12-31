package fluxer

import "time"

// StageInstanceCreate is the STAGE_INSTANCE_CREATE dispatch, sent when a stage goes live.
type StageInstanceCreate struct{ StageInstance }

// StageInstanceUpdate is the STAGE_INSTANCE_UPDATE dispatch.
type StageInstanceUpdate struct{ StageInstance }

// StageInstanceDelete is the STAGE_INSTANCE_DELETE dispatch with the stage as it was before.
type StageInstanceDelete struct{ StageInstance }

// StageCounts holds the number of participants in one stage channel. RequestCount is the number of
// raised hands. VideoEnabled is false while the stage has too many participants for video.
type StageCounts struct {
	ChannelID     string `json:"channel_id"`
	ListenerCount int    `json:"listener_count"`
	SpeakerCount  int    `json:"speaker_count"`
	RequestCount  int    `json:"request_count"`
	VideoEnabled  bool   `json:"video_enabled"`
}

// StageCountsUpdate is the STAGE_COUNTS_UPDATE dispatch. Fluxer also sends it for a stage channel
// with an audience and no live stage.
type StageCountsUpdate struct {
	GuildID string `json:"guild_id"`
	StageCounts
}

// StageVoiceStatesSync is the STAGE_VOICE_STATES_SYNC dispatch, which replaces every known voice
// state in the channel except the bot's own.
type StageVoiceStatesSync struct {
	GuildID     string       `json:"guild_id"`
	ChannelID   string       `json:"channel_id"`
	VoiceStates []VoiceState `json:"voice_states"`
}

// StageAudienceMember is one row of a stage audience list. Suppress is false while the member has
// an open invite to speak. RequestToSpeakTimestamp is set after a raised hand or an invite. User
// has no ID, and is empty when Fluxer does not have the member at hand.
type StageAudienceMember struct {
	UserID                  string     `json:"user_id"`
	ConnectionID            string     `json:"connection_id"`
	Suppress                bool       `json:"suppress"`
	RequestToSpeakTimestamp *time.Time `json:"request_to_speak_timestamp,omitempty"`
	Moderator               bool       `json:"moderator,omitempty"`
	User                    User       `json:"user"`
	Nick                    *string    `json:"nick,omitempty"`
	Avatar                  *string    `json:"avatar,omitempty"`
}

// StageAudienceListOp replaces the inclusive index range Range of a stage audience list with Items.
// There are fewer items than the range has positions when the list is shorter. Op is MemberListSync.
type StageAudienceListOp struct {
	Op    string                `json:"op"`
	Range [2]int                `json:"range"`
	Items []StageAudienceMember `json:"items"`
}

// StageAudienceListUpdate is the STAGE_AUDIENCE_LIST_UPDATE dispatch, sent for the ranges subscribed
// through GuildSubscription.StageAudience. Count is the size of the audience. Resuming does not
// replay it.
type StageAudienceListUpdate struct {
	GuildID   string                `json:"guild_id"`
	ChannelID string                `json:"channel_id"`
	Count     int                   `json:"count"`
	Ops       []StageAudienceListOp `json:"ops"`
}

// VoiceJoinQueued is the VOICE_JOIN_QUEUED dispatch. The stage takes no more joins at the moment:
// send the same VoiceStateCommand again after RetryAfter plus up to 250 milliseconds of jitter.
// Fluxer keeps the place in line for 30 seconds after that. Resuming does not replay it.
type VoiceJoinQueued struct {
	GuildID      string `json:"guild_id"`
	ChannelID    string `json:"channel_id"`
	RetryAfterMS int64  `json:"retry_after_ms"`
}

// RetryAfter returns RetryAfterMS as a duration.
func (e VoiceJoinQueued) RetryAfter() time.Duration {
	return time.Duration(e.RetryAfterMS) * time.Millisecond
}

func (StageInstanceCreate) EventName() string     { return "STAGE_INSTANCE_CREATE" }
func (StageInstanceUpdate) EventName() string     { return "STAGE_INSTANCE_UPDATE" }
func (StageInstanceDelete) EventName() string     { return "STAGE_INSTANCE_DELETE" }
func (StageCountsUpdate) EventName() string       { return "STAGE_COUNTS_UPDATE" }
func (StageVoiceStatesSync) EventName() string    { return "STAGE_VOICE_STATES_SYNC" }
func (StageAudienceListUpdate) EventName() string { return "STAGE_AUDIENCE_LIST_UPDATE" }
func (VoiceJoinQueued) EventName() string         { return "VOICE_JOIN_QUEUED" }

func init() {
	registerEvents(
		func() Event { return &StageInstanceCreate{} }, func() Event { return &StageInstanceUpdate{} },
		func() Event { return &StageInstanceDelete{} }, func() Event { return &StageCountsUpdate{} },
		func() Event { return &StageVoiceStatesSync{} }, func() Event { return &StageAudienceListUpdate{} },
		func() Event { return &VoiceJoinQueued{} },
	)
}
