package fluxer

import (
	"net/url"
	"strconv"
)

func mediaURL(media, path, hash string) string {
	if media == "" || hash == "" {
		return ""
	}
	return media + path + hash + ".webp"
}

// BannerURL builds the WebP banner URL of a user or guild on the media host. Like all URL
// functions here it returns an empty string when hash or media is empty.
func BannerURL(media, ownerID, hash string) string {
	return mediaURL(media, "/banners/"+ownerID+"/", hash)
}

// SplashURL builds the WebP URL of a guild's invite splash on the media host.
func SplashURL(media, guildID, hash string) string {
	return mediaURL(media, "/splashes/"+guildID+"/", hash)
}

// EmbedSplashURL builds the WebP URL of a guild's embed splash on the media host.
func EmbedSplashURL(media, guildID, hash string) string {
	return mediaURL(media, "/embed-splashes/"+guildID+"/", hash)
}

// RoleIconURL builds the WebP role icon URL on the media host.
func RoleIconURL(media, roleID, hash string) string {
	return mediaURL(media, "/role-icons/"+roleID+"/", hash)
}

// MemberBannerURL builds the WebP URL of a guild-specific member banner on the media host.
func MemberBannerURL(media, guildID, userID, hash string) string {
	return mediaURL(media, "/guilds/"+guildID+"/users/"+userID+"/banners/", hash)
}

// EmojiURL builds the WebP URL of a custom emoji on the media host. Animated emoji are still
// images unless MediaOptions.Animated is set.
func EmojiURL(media, emojiID string) string { return mediaURL(media, "/emojis/", emojiID) }

// StickerURL builds the WebP URL of a sticker on the media host. Animated stickers are still
// images unless MediaOptions.Animated is set.
func StickerURL(media, stickerID string) string { return mediaURL(media, "/stickers/", stickerID) }

// Encoder quality profiles for MediaOptions.Quality.
const (
	QualityLow      = "low"
	QualityHigh     = "high"
	QualityLossless = "lossless"
)

// MediaOptions changes how the media host renders an image. Size is the edge in pixels of
// avatars, icons, emoji and the like, Width and Height scale attachments and proxied media.
// Format is an output format such as png or webp. A nil Animated leaves the choice to the
// server. Download asks for a response that browsers save as a file.
type MediaOptions struct {
	Size     int
	Width    int
	Height   int
	Format   string
	Quality  string
	Animated *bool
	Download bool
}

// Apply adds the options to a URL on the media host. Other query parameters, such as the
// signature of an attachment URL, are kept. An empty or invalid URL is returned unchanged.
func (o MediaOptions) Apply(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || rawURL == "" {
		return rawURL
	}
	q := u.Query()
	for key, n := range map[string]int{"size": o.Size, "width": o.Width, "height": o.Height} {
		if n > 0 {
			q.Set(key, strconv.Itoa(n))
		}
	}
	if o.Format != "" {
		q.Set("format", o.Format)
	}
	if o.Quality != "" {
		q.Set("quality", o.Quality)
	}
	if o.Animated != nil {
		q.Set("animated", strconv.FormatBool(*o.Animated))
	}
	if o.Download {
		q.Set("download", "true")
	}
	u.RawQuery = q.Encode()
	return u.String()
}
