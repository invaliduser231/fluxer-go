package fluxer

import (
	"context"
	"net/http"
)

// SoundboardSound is a short clip that can be played in a voice channel. Volume goes from 0
// to 1. GuildID is empty for the default sounds. Available is false when the guild has more
// sounds than its limit. User is the creator and only set in API responses for members who
// may create or manage expressions, UserID only in gateway events.
type SoundboardSound struct {
	ID        string  `json:"sound_id"`
	Name      string  `json:"name"`
	Volume    float64 `json:"volume"`
	EmojiID   string  `json:"emoji_id,omitempty"`
	EmojiName string  `json:"emoji_name,omitempty"`
	GuildID   string  `json:"guild_id,omitempty"`
	Available bool    `json:"available"`
	User      *User   `json:"user,omitempty"`
	UserID    string  `json:"user_id,omitempty"`
}

// URL returns the URL of the sound's audio on the media host, or an empty string when media
// is empty.
func (s SoundboardSound) URL(media string) string { return SoundURL(media, s.ID) }

// SoundURL builds the audio URL of a soundboard sound on the media host. It returns an empty
// string when soundID or media is empty.
func SoundURL(media, soundID string) string {
	if soundID == "" || media == "" {
		return ""
	}
	return media + "/soundboard-sounds/" + soundID
}

// NewSoundboardSound is the body for CreateSoundboardSound. Sound is an MP3 or OGG file of at
// most 512 KiB and 5.2 seconds as a data URI, see ImageData. A nil Volume means 1. EmojiName
// is a Unicode emoji and ignored when EmojiID is set.
type NewSoundboardSound struct {
	Name      string   `json:"name"`
	Sound     string   `json:"sound"`
	Volume    *float64 `json:"volume,omitempty"`
	EmojiID   string   `json:"emoji_id,omitempty"`
	EmojiName string   `json:"emoji_name,omitempty"`
}

// SoundboardSoundEdit holds the fields to change on a soundboard sound. Only non-nil fields
// are sent. Setting EmojiID or EmojiName replaces both. Null lists the JSON names of fields to
// send as null: emoji_id removes the emoji, volume resets the volume to 1.
type SoundboardSoundEdit struct {
	Name      *string  `json:"name,omitempty"`
	Volume    *float64 `json:"volume,omitempty"`
	EmojiID   *string  `json:"emoji_id,omitempty"`
	EmojiName *string  `json:"emoji_name,omitempty"`
	Null      []string `json:"-"`
}

// MarshalJSON encodes the edit with the fields in Null set to null.
func (e SoundboardSoundEdit) MarshalJSON() ([]byte, error) {
	type plain SoundboardSoundEdit
	return encodeEdit(plain(e), e.Null)
}

func soundsPath(guildID string) string { return guildPath(guildID) + "/soundboard-sounds" }

// DefaultSoundboardSounds lists the sounds every user can play.
func (c *Client) DefaultSoundboardSounds(ctx context.Context) ([]SoundboardSound, error) {
	var ss []SoundboardSound
	return ss, c.Do(ctx, http.MethodGet, "/soundboard-default-sounds", nil, &ss)
}

// SoundboardSounds lists the soundboard sounds of a guild.
func (c *Client) SoundboardSounds(ctx context.Context, guildID string) ([]SoundboardSound, error) {
	var r struct {
		Items []SoundboardSound `json:"items"`
	}
	err := c.Do(ctx, http.MethodGet, soundsPath(guildID), nil, &r)
	return r.Items, err
}

// SoundboardSound fetches one soundboard sound of a guild.
func (c *Client) SoundboardSound(ctx context.Context, guildID, soundID string) (*SoundboardSound, error) {
	var s SoundboardSound
	return &s, c.Do(ctx, http.MethodGet, soundsPath(guildID)+"/"+soundID, nil, &s)
}

// SoundSource fetches the guild a soundboard sound belongs to. The guild has to be listed in
// discovery.
func (c *Client) SoundSource(ctx context.Context, guildID, soundID string) (*ExpressionSource, error) {
	var s ExpressionSource
	return &s, c.Do(ctx, http.MethodGet, "/soundboard-sounds/"+soundID+"/guild/"+guildID, nil, &s)
}

// CreateSoundboardSound uploads a soundboard sound to a guild.
func (c *Client) CreateSoundboardSound(ctx context.Context, guildID string, s NewSoundboardSound) (*SoundboardSound, error) {
	var out SoundboardSound
	return &out, c.Do(ctx, http.MethodPost, soundsPath(guildID), s, &out)
}

// ModifySoundboardSound applies e to a soundboard sound and returns the updated sound.
func (c *Client) ModifySoundboardSound(ctx context.Context, guildID, soundID string, e SoundboardSoundEdit) (*SoundboardSound, error) {
	var out SoundboardSound
	return &out, c.Do(ctx, http.MethodPatch, soundsPath(guildID)+"/"+soundID, e, &out)
}

// DeleteSoundboardSound removes a soundboard sound from a guild.
func (c *Client) DeleteSoundboardSound(ctx context.Context, guildID, soundID string) error {
	return c.Do(ctx, http.MethodDelete, soundsPath(guildID)+"/"+soundID, nil, nil)
}

// SendSoundboardSound plays a sound in the voice channel the current user is connected to.
// sourceGuildID is the guild the sound belongs to and may be empty.
func (c *Client) SendSoundboardSound(ctx context.Context, channelID, soundID, sourceGuildID string) error {
	body := map[string]string{"sound_id": soundID}
	if sourceGuildID != "" {
		body["source_guild_id"] = sourceGuildID
	}
	return c.Do(ctx, http.MethodPost, channelPath(channelID)+"/send-soundboard-sound", body, nil)
}
