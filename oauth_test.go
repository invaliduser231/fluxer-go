package fluxer_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"testing"

	"github.com/invaliduser231/fluxer-go"
	"github.com/invaliduser231/fluxer-go/fluxertest"
)

func TestOAuthFlow(t *testing.T) {
	srv, _ := setup(t)
	o := &fluxer.OAuth{
		API: srv.API(), ClientID: fluxertest.OAuthClientID, ClientSecret: fluxertest.OAuthSecret,
		RedirectURI: "https://app.example/callback", Scopes: []string{fluxer.ScopeIdentify, fluxer.ScopeGuilds},
	}
	verifier := fluxer.NewVerifier()
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noRedirect.Get(o.AuthorizeURL("st4te", verifier))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	back, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || back.Query().Get("state") != "st4te" {
		t.Fatalf("redirect %v, %v", back, err)
	}
	ctx := context.Background()
	tok, err := o.Exchange(ctx, back.Query().Get("code"), verifier)
	if err != nil || tok.Scope != "identify guilds" {
		t.Fatalf("got %+v, %v", tok, err)
	}
	u, err := o.User(ctx, tok.AccessToken)
	if err != nil || u.Username != "owner" {
		t.Errorf("got %+v, %v", u, err)
	}
	next, err := o.Refresh(ctx, tok.RefreshToken)
	if err != nil || next.AccessToken == tok.AccessToken {
		t.Errorf("got %+v, %v", next, err)
	}
	if err := o.Revoke(ctx, next.AccessToken); err != nil {
		t.Fatal(err)
	}
	if _, err := o.User(ctx, next.AccessToken); fluxer.ErrorCode(err) != "UNAUTHORIZED" {
		t.Errorf("got %v", err)
	}
	if _, err := o.Refresh(ctx, next.RefreshToken); err == nil {
		t.Error("the refresh token survived the revocation")
	}
	_, err = o.Exchange(ctx, "code-unknown", verifier)
	var oe *fluxer.OAuthError
	if !errors.As(err, &oe) || oe.Code != "invalid_grant" {
		t.Errorf("got %v", err)
	}
}

func TestBotInviteURL(t *testing.T) {
	got := fluxer.BotInviteURL("", "900", fluxer.PermSendMessages|fluxer.PermViewChannel, "3")
	want := "https://api.fluxer.app/v1/oauth2/authorize?client_id=900&guild_id=3&permissions=3072&scope=bot"
	if got != want {
		t.Errorf("got %s", got)
	}
}

func TestBotInviteLocksGuild(t *testing.T) {
	got := fluxer.BotInvite{ClientID: "900", GuildID: "3", LockGuild: true, State: "s"}.URL("https://api.test/v1/")
	if want := "https://api.test/v1/oauth2/authorize?client_id=900&disable_guild_select=true&guild_id=3&scope=bot&state=s"; got != want {
		t.Errorf("got %s", got)
	}
}

func TestOAuthResources(t *testing.T) {
	srv, _ := setup(t)
	bearer := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer tok" {
				fluxertest.WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "no")
				return
			}
			_, _ = w.Write([]byte(body))
		}
	}
	srv.HandleRaw("GET /v1/oauth2/@me", bearer(`{"application":{"id":"900","name":"Relay"},"scopes":["identify","email"],
		"expires":"2027-01-07T00:00:00.000Z","user":{"id":"1","username":"owner","email":"o@example.com","verified":true}}`))
	srv.HandleRaw("GET /v1/users/@me/connections", bearer(`[{"id":"c","type":"oauth","name":"octo","verified":true,"provider_id":"github","url":null}]`))
	o := &fluxer.OAuth{API: srv.API(), ClientID: "900"}
	ctx := context.Background()
	a, err := o.Authorization(ctx, "tok")
	if err != nil || a.Application.Name != "Relay" || a.User.Email != "o@example.com" || !a.User.Verified || a.Expires.Year() != 2027 {
		t.Errorf("got %+v, %v", a, err)
	}
	if cs, err := o.Connections(ctx, "tok"); err != nil || len(cs) != 1 || cs[0].ProviderID != "github" {
		t.Errorf("got %+v, %v", cs, err)
	}
	if _, err := o.Connections(ctx, "other"); fluxer.ErrorCode(err) != fluxer.CodeUnauthorized {
		t.Errorf("got %v", err)
	}
}

func TestOAuthGuilds(t *testing.T) {
	srv, _ := setup(t)
	srv.SetOAuthGuilds(fluxer.Guild{ID: "3", Name: "Home"})
	o := &fluxer.OAuth{API: srv.API(), ClientID: fluxertest.OAuthClientID, ClientSecret: fluxertest.OAuthSecret, RedirectURI: "https://app.example/cb"}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(o.AuthorizeURL("", ""))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	back, _ := url.Parse(resp.Header.Get("Location"))
	tok, err := o.Exchange(context.Background(), back.Query().Get("code"), "")
	if err != nil {
		t.Fatal(err)
	}
	if gs, err := o.Guilds(context.Background(), tok.AccessToken, fluxer.GuildQuery{WithCounts: true}); err != nil || len(gs) != 1 || gs[0].Name != "Home" {
		t.Errorf("got %+v, %v", gs, err)
	}
}
