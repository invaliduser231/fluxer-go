package fluxer

import (
	"context"
	"net/http"
)

// SelfAssignableRoleSection is a group of roles that members can add and remove themselves.
// Content is text shown above the roles. MaxRoles limits how many of the roles a member can
// have, nil for no limit. When RequiredRoleIDs is not empty, only members with one of those
// roles can use the section.
type SelfAssignableRoleSection struct {
	ID              string               `json:"id,omitempty"`
	Content         string               `json:"content,omitempty"`
	Roles           []SelfAssignableRole `json:"roles"`
	MaxRoles        *int                 `json:"max_roles,omitempty"`
	RequiredRoleIDs []string             `json:"required_role_ids,omitempty"`
}

// SelfAssignableRole is a role in a SelfAssignableRoleSection.
type SelfAssignableRole struct {
	ID          string `json:"id"`
	Description string `json:"description,omitempty"`
}

// SetSelfAssignableRoles replaces the self-assignable role sections of a guild and returns the
// new ones. Sections with an ID are updated, sections without one are created and sections that
// are missing from the list are removed.
func (c *Client) SetSelfAssignableRoles(ctx context.Context, guildID string, sections []SelfAssignableRoleSection) ([]SelfAssignableRoleSection, error) {
	if sections == nil {
		sections = []SelfAssignableRoleSection{}
	}
	var out []SelfAssignableRoleSection
	body := map[string][]SelfAssignableRoleSection{"sections": sections}
	return out, c.Do(ctx, http.MethodPut, guildPath(guildID)+"/self-assignable-roles", body, &out)
}
