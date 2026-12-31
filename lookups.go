package fluxer

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// UserProfile is a user's profile. Member and MemberProfile are set when the profile was
// requested for a guild, MutualGuilds and MutualFriends when ProfileQuery asks for them.
// TimezoneOffset is in minutes from UTC. Limited reports that the user hides parts of the
// profile from the current user.
type UserProfile struct {
	User                    User           `json:"user"`
	Profile                 Profile        `json:"user_profile"`
	Member                  *Member        `json:"guild_member,omitempty"`
	MemberProfile           *Profile       `json:"guild_member_profile,omitempty"`
	MutualGuilds            []MutualGuild  `json:"mutual_guilds,omitempty"`
	MutualFriends           []User         `json:"mutual_friends,omitempty"`
	Connections             []Connection   `json:"connected_accounts,omitempty"`
	Badges                  []ProfileBadge `json:"profile_badges,omitempty"`
	HiddenBadgeCount        int            `json:"hidden_profile_badge_count,omitempty"`
	PremiumType             int            `json:"premium_type,omitempty"`
	PremiumSince            *time.Time     `json:"premium_since,omitempty"`
	PremiumLifetimeSequence int            `json:"premium_lifetime_sequence,omitempty"`
	OperatorPassSince       *time.Time     `json:"operator_pass_since,omitempty"`
	TimezoneOffset          *int           `json:"timezone_offset"`
	Limited                 bool           `json:"profile_limited,omitempty"`
}

// Bio returns the account-wide bio, or an empty string.
func (p UserProfile) Bio() string { return p.Profile.Bio }

// Profile holds the profile fields of a user or of a member in one guild. BannerColor is only
// set for users.
type Profile struct {
	Bio         string `json:"bio,omitempty"`
	Pronouns    string `json:"pronouns,omitempty"`
	Banner      string `json:"banner,omitempty"`
	BannerColor *int   `json:"banner_color,omitempty"`
	AccentColor *int   `json:"accent_color,omitempty"`
}

// MutualGuild is a guild that the current user and the user of a profile are both in, with
// that user's nickname.
type MutualGuild struct {
	ID   string `json:"id"`
	Nick string `json:"nick,omitempty"`
}

// ProfileBadge is a badge on a profile. Kind names a built-in badge or is custom, Label is the
// tooltip. AssetURL is the image of a custom badge, Asset the hash of a built-in one, served as
// /badges/{hash}.webp on Instance.StaticCDN.
type ProfileBadge struct {
	Key             string        `json:"key"`
	Kind            string        `json:"kind"`
	Label           string        `json:"label"`
	Asset           string        `json:"asset,omitempty"`
	AssetURL        string        `json:"asset_url,omitempty"`
	SmallAsset      string        `json:"small_asset,omitempty"`
	AspectRatio     float64       `json:"aspect_ratio,omitempty"`
	Caption         string        `json:"caption,omitempty"`
	Href            string        `json:"href,omitempty"`
	Count           int           `json:"count,omitempty"`
	AccessibleLabel string        `json:"accessible_label,omitempty"`
	Details         *BadgeDetails `json:"details,omitempty"`
	Quote           string        `json:"quote,omitempty"`
}

// BadgeDetails is the content of the larger tooltip of a ProfileBadge.
type BadgeDetails struct {
	Title string   `json:"title"`
	Lines []string `json:"lines"`
}

// Connection types for Connection.Type.
const (
	ConnectionBluesky = "bsky"
	ConnectionDomain  = "domain"
	ConnectionOAuth   = "oauth"
)

// Connection is an external account linked to a user. ProviderID names the provider of a
// ConnectionOAuth connection.
type Connection struct {
	ID              string `json:"id"`
	Type            string `json:"type"`
	Name            string `json:"name"`
	Verified        bool   `json:"verified"`
	VisibilityFlags int    `json:"visibility_flags"`
	SortOrder       int    `json:"sort_order"`
	ProviderID      string `json:"provider_id,omitempty"`
	URL             string `json:"url,omitempty"`
}

// ProfileQuery selects the optional parts of UserProfile. A non-empty GuildID adds the user's
// membership in that guild.
type ProfileQuery struct {
	GuildID       string
	MutualGuilds  bool
	MutualFriends bool
}

// PublicApplication is the public information about an application.
type PublicApplication struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Icon         string   `json:"icon,omitempty"`
	Description  string   `json:"description,omitempty"`
	RedirectURIs []string `json:"redirect_uris"`
	Scopes       []string `json:"scopes"`
	BotPublic    bool     `json:"bot_public"`
	Bot          *User    `json:"bot,omitempty"`
}

// TokenInfo is the result of token introspection. Active reports whether the
// token is valid. Expires and IssuedAt are Unix times in seconds.
type TokenInfo struct {
	Active    bool   `json:"active"`
	Scope     string `json:"scope,omitempty"`
	ClientID  string `json:"client_id,omitempty"`
	TokenType string `json:"token_type,omitempty"`
	Expires   int64  `json:"exp,omitempty"`
	IssuedAt  int64  `json:"iat,omitempty"`
	Subject   string `json:"sub,omitempty"`
}

// UserProfile returns the profile of userID. It calls GET /users/{id}/profile.
func (c *Client) UserProfile(ctx context.Context, userID string, q ProfileQuery) (*UserProfile, error) {
	v := url.Values{}
	if q.GuildID != "" {
		v.Set("guild_id", q.GuildID)
	}
	if q.MutualGuilds {
		v.Set("with_mutual_guilds", "true")
	}
	if q.MutualFriends {
		v.Set("with_mutual_friends", "true")
	}
	var p UserProfile
	return &p, c.Do(ctx, http.MethodGet, withQuery("/users/"+userID+"/profile", v), nil, &p)
}

// TagTaken reports whether the combination of username and discriminator is
// already in use. It calls GET /users/check-tag.
func (c *Client) TagTaken(ctx context.Context, username, discriminator string) (bool, error) {
	q := url.Values{"username": {username}, "discriminator": {discriminator}}
	var r struct {
		Taken bool `json:"taken"`
	}
	err := c.Do(ctx, http.MethodGet, "/users/check-tag?"+q.Encode(), nil, &r)
	return r.Taken, err
}

// OAuthApplication returns the application of the current token. It calls
// GET /oauth2/applications/@me.
func (c *Client) OAuthApplication(ctx context.Context) (*Application, error) {
	var a Application
	return &a, c.Do(ctx, http.MethodGet, "/oauth2/applications/@me", nil, &a)
}

// PublicApplication returns the public information of an application. It
// calls GET /oauth2/applications/{id}/public.
func (c *Client) PublicApplication(ctx context.Context, applicationID string) (*PublicApplication, error) {
	var a PublicApplication
	return &a, c.Do(ctx, http.MethodGet, "/oauth2/applications/"+applicationID+"/public", nil, &a)
}

// Introspect asks the server about token at POST /oauth2/introspect,
// authenticating with the client credentials.
func (o *OAuth) Introspect(ctx context.Context, token string) (*TokenInfo, error) {
	var info TokenInfo
	return &info, o.post(ctx, "/oauth2/introspect", url.Values{"token": {token}}, &info)
}
