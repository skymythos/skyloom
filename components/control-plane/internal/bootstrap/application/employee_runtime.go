package application

import (
	"context"
	"errors"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library/mcpassetpolicy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/avatar"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// employeeRoleResolver 在雇用时复制当前可见模板，员工后续独立维护。
type employeeRoleResolver struct {
	assets interface {
		Get(context.Context, identity.Principal, string) (assetlibrary.Asset, error)
	}
	roles interface {
		PublishedManagedRelease(context.Context, identity.Principal, string, string, string) (collaboration.AgentLock, error)
	}
}

// ResolveTemplate 只在雇用时读取 Hub 当前发布，复制后员工配置独立保存。
func (a employeeRoleResolver) ResolveTemplate(ctx context.Context, p identity.Principal, id string, scope employee.ExecutionScope) (employee.TemplateDescriptor, error) {
	if a.assets == nil || a.roles == nil {
		return employee.TemplateDescriptor{}, employee.ErrUnavailable
	}
	asset, err := a.assets.Get(ctx, p, id)
	if err != nil {
		return employee.TemplateDescriptor{}, employeeRoleError(err)
	}
	if !activeEmployeeTemplate(asset) {
		return employee.TemplateDescriptor{}, employee.ErrNotReady
	}
	for _, release := range asset.Releases {
		if release.Version != asset.LatestVersion {
			continue
		}
		workspace := scope.WorkspaceID
		if workspace == "" {
			workspace = release.WorkspaceID
		}
		lock, err := a.roles.PublishedManagedRelease(ctx, p, workspace, id, release.ID)
		if err != nil {
			return employee.TemplateDescriptor{}, employeeRoleError(err)
		}
		if lock.ManagedRole == nil {
			return employee.TemplateDescriptor{}, employee.ErrNotReady
		}
		descriptor := employeeTemplateDescriptor(id, lock)
		descriptor.SourceVersion = release.Version
		descriptor.SourceWorkspaceID = asset.MaintenanceWorkspaceID
		if descriptor.SourceWorkspaceID == "" {
			descriptor.SourceWorkspaceID = release.WorkspaceID
		}
		return descriptor, nil
	}
	return employee.TemplateDescriptor{}, employee.ErrNotFound
}

func employeeTemplateDescriptor(id string, lock collaboration.AgentLock) employee.TemplateDescriptor {
	name := lock.ManagedRole.DisplayName
	if name == "" {
		name = lock.DisplayName
	}
	if name == "" {
		name = lock.ManagedRole.Name
	}
	return employee.TemplateDescriptor{TemplateID: id, DisplayName: name, AvatarPreset: lock.ManagedRole.AvatarPreset, Configuration: employeeConfiguration(lock.ManagedRole)}
}

func employeeConfiguration(role *assetlibrary.ManagedRoleSpec) employee.Configuration {
	value := employee.Configuration{Responsibility: role.Description, Instructions: role.Instructions, Roles: append([]string(nil), role.Roles...), Capabilities: []employee.CapabilityRef{}, MCPToolPolicies: mcpassetpolicy.CloneBindings(role.MCPToolPolicies)}
	if role.DefaultModel != nil {
		value.DefaultModel = &employee.ModelRef{GatewayID: role.DefaultModel.GatewayID, Model: role.DefaultModel.Model}
	}
	for _, ref := range role.CapabilityRefs {
		value.Capabilities = append(value.Capabilities, employee.CapabilityRef{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest, AssetID: ref.AssetID})
	}
	return value
}

func employeeManagedRole(value employee.Instance) *assetlibrary.ManagedRoleSpec {
	if value.Configuration == nil {
		return nil
	}
	config := value.Configuration
	seed := value.EmployeeID
	if value.TemplateID != "" {
		seed = value.TemplateID
	}
	role := &assetlibrary.ManagedRoleSpec{AgentKind: assetlibrary.AgentExecutionManagedRole, SchemaVersion: "v1", Name: "employee-" + value.EmployeeID, AvatarPreset: avatar.EffectivePreset(value.AvatarPreset, seed), DisplayName: value.DisplayName, Description: config.Responsibility, Instructions: config.Instructions, Roles: config.Roles, CapabilityRefs: []assetlibrary.ManagedCapabilityReference{}, MCPToolPolicies: mcpassetpolicy.CloneBindings(config.MCPToolPolicies)}
	if config.DefaultModel != nil {
		role.DefaultModel = &assetlibrary.ManagedModelRecommendation{GatewayID: config.DefaultModel.GatewayID, Model: config.DefaultModel.Model}
	}
	for _, ref := range config.Capabilities {
		role.CapabilityRefs = append(role.CapabilityRefs, assetlibrary.ManagedCapabilityReference{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest, AssetID: ref.AssetID})
	}
	return role
}

func employeeRuntimeLock(value employee.Instance, workspace string) collaboration.AgentLock {
	ref := value.ExecutionReference()
	return collaboration.AgentLock{IdentitySource: "employee", ExecutionKind: assetlibrary.AgentExecutionManagedRole, WorkspaceID: workspace, AssetID: value.EmployeeID, AssetName: "employee-" + value.EmployeeID, DisplayName: value.DisplayName, ReleaseID: ref.ReleaseID, ReleaseVersion: ref.Version, ReleaseDigest: ref.Digest, ManagedRole: employeeManagedRole(value)}
}

func employeeRoleError(e error) error {
	switch {
	case errors.Is(e, assetlibrary.ErrForbidden), errors.Is(e, collaboration.ErrForbidden):
		return employee.ErrForbidden
	case errors.Is(e, assetlibrary.ErrNotFound), errors.Is(e, collaboration.ErrNotFound):
		return employee.ErrNotFound
	case errors.Is(e, collaboration.ErrAgentUnavailable):
		return employee.ErrNotReady
	case errors.Is(e, assetlibrary.ErrInvalid), errors.Is(e, collaboration.ErrInvalid):
		return employee.ErrInvalid
	default:
		return e
	}
}

// employeeReadinessResolver 核对当前配置、能力与本人连接授权。
// execution/root 端口必须基于真实运行环境；未装配明确 unavailable，不能仅因 profile存在就宣称ready。
type employeeReadinessResolver struct {
	current      func() *roleAutoRuntime
	capabilities managedRoleCapabilities
	execution    func(context.Context, identity.Principal, employee.Instance, employee.ExecutionScope) (employee.Readiness, error)
	root         func(context.Context, identity.Principal, employee.Instance, employee.ExecutionScope) (employee.Readiness, error)
}

func (a employeeReadinessResolver) CheckReadiness(ctx context.Context, p identity.Principal, v employee.Instance, scope employee.ExecutionScope) (employee.Readiness, error) {
	blocked := func(reason string) (employee.Readiness, error) {
		return employee.Readiness{State: employee.Blocked, Reasons: []string{reason}}, nil
	}
	// 共享定义的成员可按当前身份检查就绪；直接雇佣没有 authoring Workspace，仍只对 owner 可见。
	if v.OwnerUserID != p.SubjectID && (v.Kind != employee.Professional || v.AuthoringWorkspaceID == "" || !p.CanAccessWorkspace(v.AuthoringWorkspaceID)) {
		return employee.Readiness{}, employee.ErrForbidden
	}
	if v.Kind == employee.Root {
		if a.root == nil {
			return employee.Readiness{State: employee.Unavailable, Reasons: []string{"root_environment_check_unavailable"}}, nil
		}
		return a.root(ctx, p, v, scope)
	}
	if v.Configuration == nil {
		return blocked("employee_configuration_missing")
	}
	if scope.WorkspaceID == "" {
		return blocked("workspace_required")
	}
	lock := employeeRuntimeLock(v, scope.WorkspaceID)
	if err := a.capabilities.ValidateManagedRoleCapabilities(ctx, p, scope.WorkspaceID, lock.ManagedRole.CapabilityRefs); err != nil {
		return blocked("capability_unavailable")
	}
	if scope.AudienceKind == "group" {
		if reason := a.capabilities.sharedGroupCapabilities(ctx, p, scope.WorkspaceID, lock.ManagedRole.CapabilityRefs); reason != "" {
			return blocked(reason)
		}
	}
	if a.current == nil || a.current() == nil {
		return employee.Readiness{}, employee.ErrUnavailable
	}
	auto := a.current()
	if auto.repo == nil || auto.control.connectors == nil {
		return employee.Readiness{}, employee.ErrUnavailable
	}
	resolved, err := auto.repo.ResolveRoleProfile(ctx, collaborationrun.ProfileQuery{EmployeeID: v.EmployeeID, OwnerUserID: p.SubjectID, WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, AgentID: v.EmployeeID})
	if err != nil {
		return employee.Readiness{}, err
	}
	refs := []collaborationrun.CapabilityRef{}
	for _, ref := range lock.ManagedRole.CapabilityRefs {
		refs = append(refs, collaborationrun.CapabilityRef{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest, AssetID: ref.AssetID})
	}
	if err := authorizeProfileConnection(ctx, auto, p, scope.WorkspaceID, resolved.Profile.ConnectionRef, refs, lock); err != nil {
		return blocked("connector_unauthorized")
	}
	if a.execution == nil {
		return employee.Readiness{State: employee.Unavailable, Reasons: []string{"execution_environment_check_unavailable"}}, nil
	}
	result, err := a.execution(ctx, p, v, scope)
	result.CapabilityRevision = collaborationrun.DigestCapabilityRefs(refs)
	if resolved.Profile.Revision < 0 {
		return employee.Readiness{}, employee.ErrInvalid
	}
	result.ProfileRevision = uint64(resolved.Profile.Revision)
	return result, err
}

func activeEmployeeTemplate(asset assetlibrary.Asset) bool {
	return asset.Kind == assetlibrary.KindAgent && asset.Status == assetlibrary.StatusActive
}

func employeeRuntimeResolver(directory *employee.Service) collaboration.EmployeeResolver {
	return func(ctx context.Context, principal identity.Principal, workspace, id string) (collaboration.AgentLock, error) {
		value, err := directory.Snapshot(ctx, principal, id, employee.ExecutionScope{WorkspaceID: workspace})
		if errors.Is(err, employee.ErrNotFound) {
			return collaboration.AgentLock{}, collaboration.ErrNotFound
		}
		if err != nil {
			return collaboration.AgentLock{}, err
		}
		return employeeRuntimeLock(value, workspace), nil
	}
}
