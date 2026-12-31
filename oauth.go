package fluxer

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// OAuth2 scopes for OAuth.Scopes. ScopeBot is used by BotInviteURL.
const (
	ScopeIdentify    = "identify"
	ScopeEmail       = "email"
	ScopeGuilds      = "guilds"
	ScopeConnections = "connections"
	ScopeBot         = "bot"
)

// Prompt modes for OAuth.Prompt.
const (
	PromptConsent = "consent"
	PromptNone    = "none"
)

// OAuth is an OAuth2 client for a Fluxer application. API is the API base URL
// and defaults to DefaultAPI. Scopes defaults to ScopeIdentify. ClientSecret may
// be empty for a public client that uses PKCE. Prompt is PromptConsent to always
// show the consent screen, PromptNone to skip it, or empty for the default. HTTP
// defaults to a client with a 15 second timeout. Requests made through OAuth are
// not rate limited or retried.
type OAuth struct {
	API          string
	ClientID     string
	ClientSecret string
	RedirectURI  string
	Scopes       []string
	Prompt       string
	HTTP         *http.Client
}

// OAuthToken is the response of the token endpoint. ExpiresIn is in seconds.
type OAuthToken struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}

// Expiry returns when the access token expires, given the time it was issued.
func (t OAuthToken) Expiry(issued time.Time) time.Time {
	return issued.Add(time.Duration(t.ExpiresIn) * time.Second)
}

// OAuthError is an error response in the OAuth2 format. Code holds the error
// field, such as invalid_grant.
type OAuthError struct {
	Code        string `json:"error"`
	Description string `json:"error_description"`
}

// Error returns the OAuth2 error code and description.
func (e *OAuthError) Error() string { return "fluxer: oauth2 " + e.Code + ": " + e.Description }

// NewVerifier returns a random PKCE code verifier. Keep it until the code is
// exchanged and pass it to both AuthorizeURL and Exchange.
func NewVerifier() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Challenge returns the S256 PKCE code challenge for verifier.
func Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (o *OAuth) base() string { return strings.TrimSuffix(cmp.Or(o.API, DefaultAPI), "/") }

// AuthorizeURL returns the authorization URL to send the user to. state is
// added when non-empty. When verifier is non-empty, its S256 challenge is added
// for PKCE.
func (o *OAuth) AuthorizeURL(state, verifier string) string {
	scopes := o.Scopes
	if len(scopes) == 0 {
		scopes = []string{ScopeIdentify}
	}
	q := url.Values{
		"response_type": {"code"},
		"client_id":     {o.ClientID},
		"redirect_uri":  {o.RedirectURI},
		"scope":         {strings.Join(scopes, " ")},
	}
	if state != "" {
		q.Set("state", state)
	}
	if o.Prompt != "" {
		q.Set("prompt", o.Prompt)
	}
	if verifier != "" {
		q.Set("code_challenge", Challenge(verifier))
		q.Set("code_challenge_method", "S256")
	}
	return o.base() + "/oauth2/authorize?" + q.Encode()
}

// BotInviteURL returns the URL that adds the bot of application clientID to a
// guild. api is the API base URL and defaults to DefaultAPI. perms is left out
// when zero, and a non-empty guildID preselects the guild.
func BotInviteURL(api, clientID string, perms Permissions, guildID string) string {
	return BotInvite{ClientID: clientID, Permissions: perms, GuildID: guildID}.URL(api)
}

// BotInvite describes a link that adds a bot to a guild or group DM. GuildID or
// GroupDMID preselects where the bot goes, and LockGuild stops the user from
// picking another guild. RedirectURI and State are optional.
type BotInvite struct {
	ClientID    string
	Permissions Permissions
	GuildID     string
	GroupDMID   string
	LockGuild   bool
	RedirectURI string
	State       string
}

// URL returns the invite link. api is the API base URL and defaults to
// DefaultAPI.
func (b BotInvite) URL(api string) string {
	q := url.Values{"client_id": {b.ClientID}, "scope": {ScopeBot}}
	for key, val := range map[string]string{"guild_id": b.GuildID, "channel_id": b.GroupDMID, "redirect_uri": b.RedirectURI, "state": b.State} {
		if val != "" {
			q.Set(key, val)
		}
	}
	if b.Permissions != 0 {
		q.Set("permissions", strconv.FormatUint(uint64(b.Permissions), 10))
	}
	if b.LockGuild {
		q.Set("disable_guild_select", "true")
	}
	return strings.TrimSuffix(cmp.Or(api, DefaultAPI), "/") + "/oauth2/authorize?" + q.Encode()
}

// Exchange trades an authorization code for a token at POST /oauth2/token.
// verifier is the PKCE verifier given to AuthorizeURL, or empty if PKCE was not
// used. Errors are *OAuthError when the server answers in the OAuth2 format and
// *APIError otherwise.
func (o *OAuth) Exchange(ctx context.Context, code, verifier string) (*OAuthToken, error) {
	form := url.Values{
		"grant_type":   {"authorization_code"},
		"code":         {code},
		"redirect_uri": {o.RedirectURI},
	}
	if verifier != "" {
		form.Set("code_verifier", verifier)
	}
	return o.token(ctx, form)
}

// Refresh trades a refresh token for a new token at POST /oauth2/token.
func (o *OAuth) Refresh(ctx context.Context, refreshToken string) (*OAuthToken, error) {
	return o.token(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}})
}

func (o *OAuth) token(ctx context.Context, form url.Values) (*OAuthToken, error) {
	var t OAuthToken
	return &t, o.post(ctx, "/oauth2/token", form, &t)
}

// post sends form with the client credentials to path.
func (o *OAuth) post(ctx context.Context, path string, form url.Values, out any) error {
	form.Set("client_id", o.ClientID)
	if o.ClientSecret != "" {
		form.Set("client_secret", o.ClientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.base()+path, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return o.do(req, out)
}

// Revoke revokes the authorization an access token belongs to at
// POST /oauth2/token/revoke. All access and refresh tokens the user has for the
// application stop working.
func (o *OAuth) Revoke(ctx context.Context, accessToken string) error {
	return o.post(ctx, "/oauth2/token/revoke", url.Values{"token": {accessToken}}, nil)
}

// RevokeRefresh does the same as Revoke for a refresh token.
func (o *OAuth) RevokeRefresh(ctx context.Context, refreshToken string) error {
	form := url.Values{"token": {refreshToken}, "token_type_hint": {"refresh_token"}}
	return o.post(ctx, "/oauth2/token/revoke", form, nil)
}

func (o *OAuth) do(req *http.Request, out any) error {
	req.Header.Set("User-Agent", "fluxer-go/"+Version)
	client := o.HTTP
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var oe OAuthError
		if json.Unmarshal(data, &oe) == nil && oe.Code != "" {
			return &oe
		}
		return apiError(resp, data)
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}
