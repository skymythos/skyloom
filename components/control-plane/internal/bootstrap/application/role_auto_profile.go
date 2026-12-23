package application

import (
	"context"
	"errors"
	"strings"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	roleimhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/roleim"
)

// ConfigureRoleProfile 把本人选择写成新的 Profile 版本。
// owner 只取登录主体，能力引用和两种摘要只取已发布角色，连接必须通过既有授权端口。
func (a *roleAutoRuntime) ConfigureRoleProfile(ctx context.Context, principal identity.Principal, command roleimhttp.RoleProfileCommand) (roleimhttp.RoleProfileResult, error) {
	if a == nil || a.service == nil {
		return roleimhttp.RoleProfileResult{}, collaborationrun.ErrAuthorityDependency
	}
	command.WorkspaceID = strings.TrimSpace(command.WorkspaceID)
	command.AgentID = strings.TrimSpace(command.AgentID)
	command.ReleaseID = strings.TrimSpace(command.ReleaseID)
	command.ProjectID = strings.TrimSpace(command.ProjectID)
	command.ConnectionRef = strings.TrimSpace(command.ConnectionRef)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(command.WorkspaceID) {
		return roleimhttp.RoleProfileResult{}, collaborationrun.ErrForbidden
	}
	if command.ExpectedRevision < 0 {
		return roleimhttp.RoleProfileResult{}, collaborationrun.ErrInvalid
	}
	if a.authority.principals == nil {
		return roleimhttp.RoleProfileResult{}, collaborationrun.ErrAuthorityDependency
	}
	organizationID, orgErr := a.authority.principals.WorkspaceOrganization(ctx, command.WorkspaceID)
	if orgErr != nil {
		return roleimhttp.RoleProfileResult{}, orgErr
	}
	if !profileOrganizationMember(principal, organizationID) {
		return roleimhttp.RoleProfileResult{}, collaborationrun.ErrForbidden
	}
	publisher, ok := a.roles.(ledRolePreparer)
	if !ok {
		return roleimhttp.RoleProfileResult{}, collaborationrun.ErrAuthorityDependency
	}
	lock, lockErr := publisher.PublishedManagedRelease(ctx, principal, command.WorkspaceID, command.AgentID, command.ReleaseID)
	if lockErr != nil {
		return roleimhttp.RoleProfileResult{}, publishedRoleError(lockErr)
	}
	if lock.AssetID != command.AgentID || lock.ReleaseID != command.ReleaseID || lock.ReleaseDigest == "" {
		return roleimhttp.RoleProfileResult{}, collaborationrun.ErrForbidden
	}
	if command.EmployeeID != "" {
		if err := a.checkEmployeeProfile(ctx, principal, command.EmployeeID, command.WorkspaceID, command.ProjectID, command.AgentID, command.ReleaseID); err != nil {
			return roleimhttp.RoleProfileResult{}, err
		}
	}
	refs, selectErr := selectPublishedCapabilities(lock, command.Selections)
	if selectErr != nil {
		return roleimhttp.RoleProfileResult{}, selectErr
	}
	if err := authorizeProfileConnection(ctx, a, principal, command.WorkspaceID, command.ConnectionRef, refs, lock); err != nil {
		return roleimhttp.RoleProfileResult{}, err
	}
	var connectionRevision uint64
	if command.ConnectionRef != "" && a.control.connectors.selected != nil {
		connection, err := a.control.connectors.selected(ctx, principal, command.WorkspaceID, command.ConnectionRef)
		if err != nil {
			return roleimhttp.RoleProfileResult{}, err
		}
		connectionRevision = connection.Revision
	}
	saved, saveErr := a.service.SaveRoleProfile(ctx, principal, collaborationrun.RoleUseProfile{
		OwnerUserID: principal.SubjectID, OrganizationID: organizationID, WorkspaceID: command.WorkspaceID,
		EmployeeID: command.EmployeeID, ProjectID: command.ProjectID, AgentID: lock.AssetID, ReleaseID: lock.ReleaseID, ExpectedRevision: command.ExpectedRevision,
		CapabilityRefs: refs, ConnectionRef: command.ConnectionRef, ConnectionRevision: connectionRevision,
	})
	if saveErr != nil {
		return roleimhttp.RoleProfileResult{}, saveErr
	}
	result := roleimhttp.RoleProfileResult{
		ProfileDigest: saved.ProfileDigest, Revision: saved.Revision, ReleaseID: lock.ReleaseID, ReleaseDigest: lock.ReleaseDigest,
		CapabilityDigest: saved.CapabilityDigest, ConnectionRef: saved.ConnectionRef,
		Selections: make([]roleimhttp.RoleProfileRef, 0, len(saved.CapabilityRefs)),
	}
	for _, ref := range saved.CapabilityRefs {
		result.Selections = append(result.Selections, roleimhttp.RoleProfileRef{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest})
	}
	return result, nil
}

func profileOrganizationMember(p identity.Principal, id string) bool {
	for _, org := range p.Organizations {
		if org.ID == id && (org.Status == "" || org.Status == identity.OrganizationActive) {
			return true
		}
	}
	return false
}

func selectPublishedCapabilities(lock collaboration.AgentLock, selections []roleimhttp.RoleProfileSelection) ([]collaborationrun.CapabilityRef, error) {
	// 无显式选择时只保留发布的必需能力，允许无附加能力的角色初始化。
	if lock.ManagedRole == nil || len(selections) > len(lock.ManagedRole.CapabilityRefs) {
		return nil, collaborationrun.ErrInvalid
	}
	seen := make(map[string]struct{}, len(selections))
	refs := make([]collaborationrun.CapabilityRef, 0, len(selections))
	for _, selection := range selections {
		kind, name := strings.TrimSpace(selection.Kind), strings.TrimSpace(selection.Name)
		if _, exists := seen[kind+"\x00"+name]; exists {
			return nil, collaborationrun.ErrInvalid
		}
		seen[kind+"\x00"+name] = struct{}{}
		var matched *assetlibrary.ManagedCapabilityReference
		for index := range lock.ManagedRole.CapabilityRefs {
			ref := &lock.ManagedRole.CapabilityRefs[index]
			if ref.Kind == kind && ref.Name == name {
				if matched != nil {
					return nil, collaborationrun.ErrConflict
				}
				matched = ref
			}
		}
		if matched == nil {
			return nil, collaborationrun.ErrForbidden
		}
		refs = append(refs, collaborationrun.CapabilityRef{Kind: matched.Kind, Name: matched.Name, Version: matched.Version, Digest: matched.Digest, AssetID: matched.AssetID})
	}
	for _, ref := range lock.ManagedRole.CapabilityRefs {
		if _, selected := seen[ref.Kind+"\x00"+ref.Name]; ref.IsRequired() && !selected {
			refs = append(refs, collaborationrun.CapabilityRef{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest, AssetID: ref.AssetID})
		}
	}
	return refs, nil
}

func authorizeProfileConnection(ctx context.Context, auto *roleAutoRuntime, principal identity.Principal, workspaceID, connectionRef string, refs []collaborationrun.CapabilityRef, locks ...collaboration.AgentLock) error {
	selected, err := profileConnectorReferences(refs, locks)
	if err != nil {
		return err
	}
	needsConnector, err := auto.control.connectors.required(ctx, principal, workspaceID, selected)
	if err != nil {
		return err
	}
	if !needsConnector {
		if connectionRef != "" {
			return collaborationrun.ErrInvalid
		}
		return nil
	}
	if connectionRef == "" || auto.control.connectors == nil || auto.control.connectors.allow == nil {
		return collaborationrun.ErrForbidden
	}
	allowed, err := auto.control.connectors.allow(ctx, principal, workspaceID, connectionRef)
	if err != nil {
		return err
	}
	if !allowed {
		return collaborationrun.ErrForbidden
	}
	return nil
}

func publishedRoleError(err error) error {
	switch {
	case errors.Is(err, collaboration.ErrForbidden):
		return collaborationrun.ErrForbidden
	case errors.Is(err, collaboration.ErrAgentUnavailable), errors.Is(err, collaboration.ErrNotFound):
		return collaborationrun.ErrNotFound
	case errors.Is(err, collaboration.ErrInvalid):
		return collaborationrun.ErrInvalid
	default:
		return err
	}
}

func (a *roleAutoRuntime) ReadRoleProfile(ctx context.Context, p identity.Principal, q roleimhttp.RoleProfileQuery) (roleimhttp.RoleProfileResult, error) {
	if a == nil || a.service == nil || a.authority.principals == nil {
		return roleimhttp.RoleProfileResult{}, collaborationrun.ErrAuthorityDependency
	}
	org, err := a.authority.principals.WorkspaceOrganization(ctx, q.WorkspaceID)
	if err != nil {
		return roleimhttp.RoleProfileResult{}, err
	}
	if !p.CanAccessWorkspace(q.WorkspaceID) || !profileOrganizationMember(p, org) {
		return roleimhttp.RoleProfileResult{}, collaborationrun.ErrForbidden
	}
	resolved, err := a.service.ResolveRoleProfile(ctx, p, collaborationrun.ProfileQuery{EmployeeID: q.EmployeeID, OwnerUserID: p.SubjectID, WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, AgentID: q.AgentID})
	if err != nil {
		return roleimhttp.RoleProfileResult{}, err
	}
	if resolved.Status != "ready" {
		return roleimhttp.RoleProfileResult{}, collaborationrun.ErrNotFound
	}
	publisher, ok := a.roles.(ledRolePreparer)
	if !ok {
		return roleimhttp.RoleProfileResult{}, collaborationrun.ErrAuthorityDependency
	}
	profile := resolved.Profile
	if q.EmployeeID != "" {
		if err := a.checkEmployeeProfile(ctx, p, q.EmployeeID, q.WorkspaceID, q.ProjectID, q.AgentID, profile.ReleaseID); err != nil {
			return roleimhttp.RoleProfileResult{}, err
		}
	}
	if profile.OrganizationID != org {
		return roleimhttp.RoleProfileResult{}, collaborationrun.ErrForbidden
	}
	lock, err := publisher.PublishedManagedRelease(ctx, p, q.WorkspaceID, q.AgentID, profile.ReleaseID)
	if err != nil {
		return roleimhttp.RoleProfileResult{}, publishedRoleError(err)
	}
	result := roleimhttp.RoleProfileResult{ProfileDigest: collaborationrun.ProfileSnapshotDigest(profile), Revision: profile.Revision, ReleaseID: profile.ReleaseID, ReleaseDigest: lock.ReleaseDigest, CapabilityDigest: profile.CapabilityDigest, ConnectionRef: profile.ConnectionRef, Selections: make([]roleimhttp.RoleProfileRef, 0, len(profile.CapabilityRefs))}
	for _, ref := range profile.CapabilityRefs {
		result.Selections = append(result.Selections, roleimhttp.RoleProfileRef{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest})
	}
	return result, nil
}

func (a *roleAutoRuntime) checkEmployeeProfile(ctx context.Context, p identity.Principal, id, ws, project, agent, release string) error {
	if a.employees == nil {
		return collaborationrun.ErrAuthorityDependency
	}
	v, e := a.employees.Get(ctx, p, id, employee.ExecutionScope{WorkspaceID: ws, ProjectID: project})
	if e != nil {
		if errors.Is(e, employee.ErrNotFound) || errors.Is(e, employee.ErrForbidden) {
			return collaborationrun.ErrForbidden
		}
		return e
	}
	if v.OwnerUserID != p.SubjectID || v.Lifecycle != employee.Active || v.Configuration == nil || v.ExecutionReference().AssetID != agent || v.ExecutionReference().ReleaseID != release {
		return collaborationrun.ErrTargetMismatch
	}
	return nil
}
