package fluxer

// GuildSoundboardSoundCreate is the GUILD_SOUNDBOARD_SOUND_CREATE dispatch.
type GuildSoundboardSoundCreate struct{ SoundboardSound }

// GuildSoundboardSoundUpdate is the GUILD_SOUNDBOARD_SOUND_UPDATE dispatch.
type GuildSoundboardSoundUpdate struct{ SoundboardSound }

// GuildSoundboardSoundDelete is the GUILD_SOUNDBOARD_SOUND_DELETE dispatch.
type GuildSoundboardSoundDelete struct {
	GuildID string `json:"guild_id"`
	SoundID string `json:"sound_id"`
}

// GuildSoundboardSoundsUpdate is the GUILD_SOUNDBOARD_SOUNDS_UPDATE dispatch. It lists only the
// sounds that changed; the guild keeps its other sounds.
type GuildSoundboardSoundsUpdate struct {
	GuildID string            `json:"guild_id"`
	Sounds  []SoundboardSound `json:"soundboard_sounds"`
}

// SoundboardSounds is the SOUNDBOARD_SOUNDS dispatch with every sound of one guild, the answer to
// Session.RequestSoundboardSounds. Sounds is empty when the guild has no soundboard.
type SoundboardSounds struct {
	GuildID string            `json:"guild_id"`
	Sounds  []SoundboardSound `json:"soundboard_sounds"`
}

// Animation types for VoiceChannelEffectSend.AnimationType.
const (
	EffectAnimationPremium = 0
	EffectAnimationBasic   = 1
)

// VoiceChannelEffectSend is the VOICE_CHANNEL_EFFECT_SEND dispatch, sent to everyone in a voice
// channel when someone plays a soundboard sound there. AnimationType is nil for a sound without an
// animation, and GuildID is empty in a call.
type VoiceChannelEffectSend struct {
	ChannelID     string         `json:"channel_id"`
	GuildID       string         `json:"guild_id,omitempty"`
	UserID        string         `json:"user_id"`
	AnimationType *int           `json:"animation_type"`
	AnimationID   int            `json:"animation_id"`
	Emoji         *ReactionEmoji `json:"emoji"`
	SoundID       string         `json:"sound_id"`
	SoundVolume   float64        `json:"sound_volume"`
}

func (GuildSoundboardSoundCreate) EventName() string  { return "GUILD_SOUNDBOARD_SOUND_CREATE" }
func (GuildSoundboardSoundUpdate) EventName() string  { return "GUILD_SOUNDBOARD_SOUND_UPDATE" }
func (GuildSoundboardSoundDelete) EventName() string  { return "GUILD_SOUNDBOARD_SOUND_DELETE" }
func (GuildSoundboardSoundsUpdate) EventName() string { return "GUILD_SOUNDBOARD_SOUNDS_UPDATE" }
func (SoundboardSounds) EventName() string            { return "SOUNDBOARD_SOUNDS" }
func (VoiceChannelEffectSend) EventName() string      { return "VOICE_CHANNEL_EFFECT_SEND" }

func init() {
	registerEvents(
		func() Event { return &GuildSoundboardSoundCreate{} }, func() Event { return &GuildSoundboardSoundUpdate{} },
		func() Event { return &GuildSoundboardSoundDelete{} }, func() Event { return &GuildSoundboardSoundsUpdate{} },
		func() Event { return &SoundboardSounds{} }, func() Event { return &VoiceChannelEffectSend{} },
	)
}
