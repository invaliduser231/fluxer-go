package fluxer

import (
	"context"
	"net/http"
)

// NewRole is the body for CreateRole. Zero Color and Permissions are omitted, so the
// server applies its defaults for them. A role shows Icon, a data URI from ImageData, or
// UnicodeEmoji. IconSourceRoleID copies the icon of another role in the guild instead.
type NewRole struct {
	Name             string      `json:"name"`
	Color            int         `json:"color,omitempty"`
	Permissions      Permissions `json:"permissions,omitempty"`
	Icon             string      `json:"icon,omitempty"`
	UnicodeEmoji     string      `json:"unicode_emoji,omitempty"`
	IconSourceRoleID string      `json:"icon_source_role_id,omitempty"`
}

// RoleEdit holds the fields to change on a role. Only non-nil fields are sent. Icon is a data
// URI, and a pointer to an empty Icon or UnicodeEmoji removes it. Null lists the JSON names of
// other fields to reset, for example "hoist_position".
type RoleEdit struct {
	Name          *string      `json:"name,omitempty"`
	Color         *int         `json:"color,omitempty"`
	Permissions   *Permissions `json:"permissions,omitempty"`
	Hoist         *bool        `json:"hoist,omitempty"`
	HoistPosition *int         `json:"hoist_position,omitempty"`
	Mentionable   *bool        `json:"mentionable,omitempty"`
	Icon          *string      `json:"icon,omitempty"`
	UnicodeEmoji  *string      `json:"unicode_emoji,omitempty"`
	Null          []string     `json:"-"`
}

// MarshalJSON encodes the edit with the fields in Null set to null.
func (e RoleEdit) MarshalJSON() ([]byte, error) {
	type plain RoleEdit
	return encodeEdit(plain(e), e.Null)
}

// RolePosition sets the position of one role in ModifyRolePositions.
type RolePosition struct {
	ID       string `json:"id"`
	Position int    `json:"position"`
}

// Roles lists the roles of a guild.
func (c *Client) Roles(ctx context.Context, guildID string) ([]Role, error) {
	var roles []Role
	return roles, c.Do(ctx, http.MethodGet, guildPath(guildID)+"/roles", nil, &roles)
}

// CreateRole creates a role in a guild.
func (c *Client) CreateRole(ctx context.Context, guildID string, r NewRole) (*Role, error) {
	var role Role
	return &role, c.Do(ctx, http.MethodPost, guildPath(guildID)+"/roles", r, &role)
}

// ModifyRole applies e to a role and returns the updated role.
func (c *Client) ModifyRole(ctx context.Context, guildID, roleID string, e RoleEdit) (*Role, error) {
	var role Role
	return &role, c.Do(ctx, http.MethodPatch, guildPath(guildID)+"/roles/"+roleID, e, &role)
}

// DeleteRole deletes a role.
func (c *Client) DeleteRole(ctx context.Context, guildID, roleID string) error {
	return c.Do(ctx, http.MethodDelete, guildPath(guildID)+"/roles/"+roleID, nil, nil)
}

// ModifyRolePositions reorders roles in a guild. The new order arrives as a GuildRoleUpdateBulk
// event.
func (c *Client) ModifyRolePositions(ctx context.Context, guildID string, positions []RolePosition) error {
	return c.Do(ctx, http.MethodPatch, guildPath(guildID)+"/roles", positions, nil)
}

// RoleMemberCounts returns the number of members per role ID, without the @everyone role.
func (c *Client) RoleMemberCounts(ctx context.Context, guildID string) (map[string]int, error) {
	var counts map[string]int
	err := c.Do(ctx, http.MethodGet, guildPath(guildID)+"/roles/member-counts", nil, &counts)
	return counts, err
}
