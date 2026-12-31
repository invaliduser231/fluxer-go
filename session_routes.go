package fluxer

import (
	"context"
	"net/http"
)

// Logout revokes the session of the client's token (POST /auth/logout). Fluxer accepts the call
// for a bot token but does not revoke it.
func (c *Client) Logout(ctx context.Context) error {
	return c.Do(ctx, http.MethodPost, "/auth/logout", nil, nil)
}
