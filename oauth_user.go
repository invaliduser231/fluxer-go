package fluxer

import (
	"context"
	"net/http"
	"time"
)

// Authorization describes what an access token was issued for. User is only set
// when the token has ScopeIdentify.
type Authorization struct {
	Application PublicApplication `json:"application"`
	Scopes      []string          `json:"scopes"`
	Expires     time.Time         `json:"expires"`
	User        *OwnUser          `json:"user,omitempty"`
}

func (o *OAuth) get(ctx context.Context, accessToken, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.base()+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	return o.do(req, out)
}

// User returns the user an access token belongs to. The token needs
// ScopeIdentify, and ScopeEmail for Email and Verified. It calls
// GET /oauth2/userinfo.
func (o *OAuth) User(ctx context.Context, accessToken string) (*OwnUser, error) {
	var u OwnUser
	return &u, o.get(ctx, accessToken, "/oauth2/userinfo", &u)
}

// Authorization returns the application, scopes and expiry of an access token.
// It calls GET /oauth2/@me.
func (o *OAuth) Authorization(ctx context.Context, accessToken string) (*Authorization, error) {
	var a Authorization
	return &a, o.get(ctx, accessToken, "/oauth2/@me", &a)
}

// Guilds lists the guilds of the user an access token belongs to. The token
// needs ScopeGuilds.
func (o *OAuth) Guilds(ctx context.Context, accessToken string, q GuildQuery) ([]Guild, error) {
	var gs []Guild
	return gs, o.get(ctx, accessToken, withQuery("/users/@me/guilds", q.values()), &gs)
}

// Guild returns one guild of the user an access token belongs to. The token
// needs ScopeGuilds.
func (o *OAuth) Guild(ctx context.Context, accessToken, guildID string) (*Guild, error) {
	var g Guild
	return &g, o.get(ctx, accessToken, guildPath(guildID), &g)
}

// Roles lists the roles of a guild of the user an access token belongs to. The
// token needs ScopeGuilds.
func (o *OAuth) Roles(ctx context.Context, accessToken, guildID string) ([]Role, error) {
	var rs []Role
	return rs, o.get(ctx, accessToken, guildPath(guildID)+"/roles", &rs)
}

// Connections lists the external accounts of the user an access token belongs
// to. The token needs ScopeConnections.
func (o *OAuth) Connections(ctx context.Context, accessToken string) ([]Connection, error) {
	var cs []Connection
	return cs, o.get(ctx, accessToken, "/users/@me/connections", &cs)
}
