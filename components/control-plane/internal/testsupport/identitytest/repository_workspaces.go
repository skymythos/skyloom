package identitytest

import (
	"bytes"
	"context"
	"sort"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func listOrganizations(ctx context.Context, organizations map[string]identity.Organization, memberships map[string]identity.OrganizationMembership, userID string, all bool) ([]identity.Organization, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	values := []identity.Organization{}
	for _, org := range organizations {
		if all {
			values = append(values, org)
			continue
		}
		if _, exists := memberships[organizationMembershipKey(org.ID, userID)]; exists {
			values = append(values, org)
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].Slug < values[j].Slug })
	return values, nil
}
func countOrganizationMembers(ctx context.Context, users map[string]identity.User, organizations map[string]identity.Organization, memberships map[string]identity.OrganizationMembership, organizationID string) (int, error) {
	if _, err := findOrganization(ctx, organizations, organizationID); err != nil {
		return 0, err
	}
	count := 0
	for _, membership := range memberships {
		if user, ok := users[membership.UserID]; membership.OrganizationID == organizationID && ok && !user.IsService() && user.Status != identity.UserDeleted {
			count++
		}
	}
	return count, nil
}
func saveOrganization(ctx context.Context, organizations map[string]identity.Organization, org identity.Organization, expected uint64) (identity.Organization, error) {
	current, err := findOrganization(ctx, organizations, org.ID)
	if err != nil {
		return identity.Organization{}, err
	}
	if current.Revision != expected {
		return identity.Organization{}, identity.ErrConflict
	}
	for id, candidate := range organizations {
		if id != org.ID && candidate.Slug == org.Slug {
			return identity.Organization{}, identity.ErrConflict
		}
	}
	org.Revision = expected + 1
	organizations[org.ID] = org
	return org, nil
}
func organizationMembershipKey(organizationID, userID string) string {
	return organizationID + "\x00" + userID
}
func ensureActiveMembershipUser(ctx context.Context, users map[string]identity.User, userID string) error {
	user, err := findUserByID(ctx, users, userID)
	if err != nil {
		return err
	}
	if user.Status == identity.UserDeleted {
		return identity.ErrConflict
	}
	return nil
}

func upsertOrganizationMembership(ctx context.Context, users map[string]identity.User, organizations map[string]identity.Organization, memberships map[string]identity.OrganizationMembership, membership identity.OrganizationMembership) error {
	if err := ensureActiveMembershipUser(ctx, users, membership.UserID); err != nil {
		return err
	}
	if _, err := findOrganization(ctx, organizations, membership.OrganizationID); err != nil {
		return err
	}
	memberships[organizationMembershipKey(membership.OrganizationID, membership.UserID)] = membership
	return nil
}
func listOrganizationMemberships(ctx context.Context, users map[string]identity.User, memberships map[string]identity.OrganizationMembership, userID string) ([]identity.OrganizationMembership, error) {
	if _, err := findUserByID(ctx, users, userID); err != nil {
		return nil, err
	}
	values := []identity.OrganizationMembership{}
	for _, membership := range memberships {
		if membership.UserID == userID {
			values = append(values, membership)
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].OrganizationID < values[j].OrganizationID })
	return values, nil
}
func createWorkspace(ctx context.Context, ws map[string]identity.Workspace, w identity.Workspace) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, ok := ws[w.ID]; ok {
		return identity.ErrConflict
	}
	if w.OrganizationID == "" {
		w.OrganizationID = identity.DefaultOrganizationID
	}
	if w.Region == "" {
		w.Region = "default"
	}
	if w.Status == "" {
		w.Status = "active"
	}
	if w.Revision == 0 {
		w.Revision = 1
	}
	if w.UpdatedAt.IsZero() {
		w.UpdatedAt = w.CreatedAt
	}
	ws[w.ID] = w
	return nil
}
func findWorkspace(ctx context.Context, ws map[string]identity.Workspace, id string) (identity.Workspace, error) {
	if err := ctx.Err(); err != nil {
		return identity.Workspace{}, err
	}
	w, ok := ws[id]
	if !ok {
		return identity.Workspace{}, identity.ErrNotFound
	}
	return w, nil
}
func listWorkspaces(ctx context.Context, workspaces map[string]identity.Workspace, organizationID string, all bool) ([]identity.Workspace, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	values := []identity.Workspace{}
	for _, value := range workspaces {
		if all || value.OrganizationID == organizationID {
			values = append(values, value)
		}
	}
	sort.Slice(values, func(i, j int) bool {
		if values[i].Name == values[j].Name {
			return values[i].ID < values[j].ID
		}
		return values[i].Name < values[j].Name
	})
	return values, nil
}
func saveWorkspace(ctx context.Context, workspaces map[string]identity.Workspace, value identity.Workspace, expected uint64) (identity.Workspace, error) {
	current, err := findWorkspace(ctx, workspaces, value.ID)
	if err != nil {
		return identity.Workspace{}, err
	}
	if current.Revision != expected {
		return identity.Workspace{}, identity.ErrConflict
	}
	value.Revision = expected + 1
	workspaces[value.ID] = value
	return value, nil
}
func membershipKey(u, w string) string { return u + "\x00" + w }
func upsertMembership(ctx context.Context, users map[string]identity.User, ws map[string]identity.Workspace, ms map[string]identity.Membership, m identity.Membership) error {
	if e := ensureActiveMembershipUser(ctx, users, m.UserID); e != nil {
		return e
	}
	if _, e := findWorkspace(ctx, ws, m.WorkspaceID); e != nil {
		return e
	}
	ms[membershipKey(m.UserID, m.WorkspaceID)] = m
	return nil
}
func listMemberships(ctx context.Context, users map[string]identity.User, workspaces map[string]identity.Workspace, ms map[string]identity.Membership, id string) ([]identity.Membership, error) {
	if _, e := findUserByID(ctx, users, id); e != nil {
		return nil, e
	}
	v := []identity.Membership{}
	for _, m := range ms {
		if m.UserID == id {
			if workspace, exists := workspaces[m.WorkspaceID]; exists {
				m.OrganizationID = workspace.OrganizationID
			}
			v = append(v, m)
		}
	}
	sort.Slice(v, func(i, j int) bool { return v[i].WorkspaceID < v[j].WorkspaceID })
	return v, nil
}
func listWorkspaceMembers(ctx context.Context, users map[string]identity.User, workspaces map[string]identity.Workspace, memberships map[string]identity.Membership, workspaceID string) ([]identity.WorkspaceMemberView, error) {
	if _, err := findWorkspace(ctx, workspaces, workspaceID); err != nil {
		return nil, err
	}
	values := []identity.WorkspaceMemberView{}
	for _, membership := range memberships {
		if membership.WorkspaceID != workspaceID {
			continue
		}
		user, ok := users[membership.UserID]
		if !ok || user.IsService() || user.Status == identity.UserDeleted {
			continue
		}
		values = append(values, identity.WorkspaceMemberView{UserID: user.ID, Email: user.Email, DisplayName: user.DisplayName, Status: user.Status, Kind: user.KindOrHuman(), Role: membership.Role, JoinedAt: membership.CreatedAt})
	}
	sort.Slice(values, func(i, j int) bool { return values[i].Email < values[j].Email })
	return values, nil
}
func deleteMembership(ctx context.Context, memberships map[string]identity.Membership, userID, workspaceID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	key := membershipKey(userID, workspaceID)
	if _, ok := memberships[key]; !ok {
		return identity.ErrNotFound
	}
	delete(memberships, key)
	return nil
}
func createInvitation(ctx context.Context, users map[string]identity.User, workspaces map[string]identity.Workspace, invitations map[string]identity.WorkspaceInvitation, invitation identity.WorkspaceInvitation) error {
	if _, err := findWorkspace(ctx, workspaces, invitation.WorkspaceID); err != nil {
		return err
	}
	if _, err := findUserByID(ctx, users, invitation.InvitedBy); err != nil {
		return err
	}
	if _, exists := invitations[invitation.ID]; exists {
		return identity.ErrConflict
	}
	for _, current := range invitations {
		if bytes.Equal(current.TokenHash, invitation.TokenHash) {
			return identity.ErrConflict
		}
	}
	invitation.TokenHash = append([]byte(nil), invitation.TokenHash...)
	invitations[invitation.ID] = invitation
	return nil
}
func findInvitationByTokenHash(ctx context.Context, invitations map[string]identity.WorkspaceInvitation, hash []byte) (identity.WorkspaceInvitation, error) {
	if err := ctx.Err(); err != nil {
		return identity.WorkspaceInvitation{}, err
	}
	for _, invitation := range invitations {
		if bytes.Equal(invitation.TokenHash, hash) {
			invitation.TokenHash = append([]byte(nil), invitation.TokenHash...)
			return invitation, nil
		}
	}
	return identity.WorkspaceInvitation{}, identity.ErrNotFound
}
func listInvitations(ctx context.Context, workspaces map[string]identity.Workspace, invitations map[string]identity.WorkspaceInvitation, workspaceID string) ([]identity.WorkspaceInvitation, error) {
	if _, err := findWorkspace(ctx, workspaces, workspaceID); err != nil {
		return nil, err
	}
	values := []identity.WorkspaceInvitation{}
	for _, invitation := range invitations {
		if invitation.WorkspaceID == workspaceID {
			invitation.TokenHash = nil
			values = append(values, invitation)
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].CreatedAt.After(values[j].CreatedAt) })
	return values, nil
}
func acceptInvitation(ctx context.Context, invitations map[string]identity.WorkspaceInvitation, id string, at time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	invitation, ok := invitations[id]
	if !ok || invitation.AcceptedAt != nil || invitation.RevokedAt != nil || !at.Before(invitation.ExpiresAt) {
		return identity.ErrConflict
	}
	invitation.AcceptedAt = &at
	invitations[id] = invitation
	return nil
}
func revokeInvitation(ctx context.Context, invitations map[string]identity.WorkspaceInvitation, id, workspaceID string, at time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	invitation, ok := invitations[id]
	if !ok || invitation.WorkspaceID != workspaceID || invitation.AcceptedAt != nil || invitation.RevokedAt != nil {
		return identity.ErrNotFound
	}
	invitation.RevokedAt = &at
	invitations[id] = invitation
	return nil
}
func sessionKey(h []byte) string { return string(h) }
func createSession(ctx context.Context, users map[string]identity.User, ss map[string]identity.Session, s identity.Session) error {
	if _, e := findUserByID(ctx, users, s.UserID); e != nil {
		return e
	}
	k := sessionKey(s.TokenHash)
	if _, ok := ss[k]; ok {
		return identity.ErrConflict
	}
	s.TokenHash = append([]byte(nil), s.TokenHash...)
	ss[k] = s
	return nil
}
func findSession(ctx context.Context, ss map[string]identity.Session, h []byte) (identity.Session, error) {
	if err := ctx.Err(); err != nil {
		return identity.Session{}, err
	}
	s, ok := ss[sessionKey(h)]
	if !ok {
		return identity.Session{}, identity.ErrNotFound
	}
	s.TokenHash = append([]byte(nil), s.TokenHash...)
	return s, nil
}
func touchSession(ctx context.Context, ss map[string]identity.Session, id string, h []byte, s identity.Session) error {
	old, e := findSession(ctx, ss, h)
	if e != nil {
		return e
	}
	if old.ID != id || !bytes.Equal(old.TokenHash, h) {
		return identity.ErrConflict
	}
	s.TokenHash = append([]byte(nil), h...)
	ss[sessionKey(h)] = s
	return nil
}
func revokeSession(ctx context.Context, ss map[string]identity.Session, id string, h []byte) error {
	s, e := findSession(ctx, ss, h)
	if e != nil {
		return e
	}
	if s.ID != id {
		return identity.ErrConflict
	}
	delete(ss, sessionKey(h))
	return nil
}
