package fluxer_test

import (
	"testing"

	"github.com/invaliduser231/fluxer-go"
)

func TestMediaURLs(t *testing.T) {
	const media = "https://media.test"
	role := fluxer.Role{ID: "40", Icon: "ab"}
	for got, want := range map[string]string{
		fluxer.BannerURL(media, "3", "a_x"):          media + "/banners/3/a_x.webp",
		fluxer.SplashURL(media, "3", "x"):            media + "/splashes/3/x.webp",
		fluxer.EmbedSplashURL(media, "3", "x"):       media + "/embed-splashes/3/x.webp",
		fluxer.MemberBannerURL(media, "3", "7", "x"): media + "/guilds/3/users/7/banners/x.webp",
		fluxer.EmojiURL(media, "77"):                 media + "/emojis/77.webp",
		fluxer.StickerURL(media, "78"):               media + "/stickers/78.webp",
		role.IconURL(media):                          media + "/role-icons/40/ab.webp",
		fluxer.Role{ID: "40"}.IconURL(media):         "",
	} {
		if got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

func TestMediaOptions(t *testing.T) {
	o := fluxer.MediaOptions{Size: 256, Animated: new(false), Quality: fluxer.QualityHigh}
	if got := o.Apply("https://media.test/emojis/77.webp"); got != "https://media.test/emojis/77.webp?animated=false&quality=high&size=256" {
		t.Errorf("got %s", got)
	}
	signed := "https://media.test/attachments/1/2/a%20b.png?ex=1&hm=3&is=2"
	if got := (fluxer.MediaOptions{Width: 100, Format: "webp"}).Apply(signed); got != "https://media.test/attachments/1/2/a%20b.png?ex=1&format=webp&hm=3&is=2&width=100" {
		t.Errorf("got %s", got)
	}
	if got := o.Apply(""); got != "" {
		t.Errorf("got %s", got)
	}
}
