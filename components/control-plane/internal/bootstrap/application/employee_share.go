package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// employeeSharePublisher 保存唯一的当前员工定义，创建与可见性调整共用资产库的保存合同。
type employeeSharePublisher struct {
	assets interface {
		Get(context.Context, identity.Principal, string) (assetlibrary.Asset, error)
		List(context.Context, identity.Principal, assetlibrary.ListRequest) ([]assetlibrary.Asset, error)
		Create(context.Context, identity.Principal, assetlibrary.CreateRequest) (assetlibrary.Asset, error)
		SaveDraft(context.Context, identity.Principal, assetlibrary.SaveDraftRequest) (assetlibrary.Asset, error)
	}
}

// SaveEmployeeDefinition 首次保存默认为 Workspace，之后保留资产当前可见性。
func (p employeeSharePublisher) SaveEmployeeDefinition(ctx context.Context, principal identity.Principal, value employee.Instance) (employee.ShareResult, error) {
	return p.saveDefinition(ctx, principal, value, value.AuthoringWorkspaceID, "")
}

func (p employeeSharePublisher) ShareEmployee(ctx context.Context, principal identity.Principal, value employee.Instance, request employee.ShareRequest) (employee.ShareResult, error) {
	scope := assetlibrary.ScopeWorkspace
	if request.Scope == "public" {
		scope = assetlibrary.ScopePublic
	}
	return p.saveDefinition(ctx, principal, value, request.WorkspaceID, scope)
}

func (p employeeSharePublisher) saveDefinition(ctx context.Context, principal identity.Principal, value employee.Instance, workspace string, target assetlibrary.Scope) (employee.ShareResult, error) {
	if p.assets == nil || value.Configuration == nil {
		return employee.ShareResult{}, employee.ErrUnavailable
	}
	if workspace == "" || !principal.CanWriteWorkspace(workspace) {
		return employee.ShareResult{}, employee.ErrForbidden
	}
	asset, err := p.findDefinition(ctx, principal, value, workspace)
	if err != nil {
		return employee.ShareResult{}, employeeRoleError(err)
	}
	if asset != nil && asset.MaintenanceWorkspaceID != "" && asset.MaintenanceWorkspaceID != workspace {
		return employee.ShareResult{}, employee.ErrForbidden
	}
	target = employeeDefinitionScope(target, asset)
	if result, reusable := currentEmployeeDefinition(asset, value, target); reusable {
		return result, nil
	}
	return p.writeDefinition(ctx, principal, value, workspace, target, asset)
}

func employeeDefinitionScope(target assetlibrary.Scope, asset *assetlibrary.Asset) assetlibrary.Scope {
	if target != "" {
		return target
	}
	if asset != nil && asset.Scope == assetlibrary.ScopePublic {
		return assetlibrary.ScopePublic
	}
	return assetlibrary.ScopeWorkspace
}

func currentEmployeeDefinition(asset *assetlibrary.Asset, value employee.Instance, target assetlibrary.Scope) (employee.ShareResult, bool) {
	if asset == nil || asset.Scope != target || asset.Status != assetlibrary.StatusActive {
		return employee.ShareResult{}, false
	}
	if asset.DisplayName != value.DisplayName || asset.Draft == nil || !sameEmployeeDefinition(asset.Draft.Content, value) {
		return employee.ShareResult{}, false
	}
	latest := latestSharedRelease(*asset)
	if latest == nil || !sameEmployeeDefinition(latest.Content, value) {
		return employee.ShareResult{}, false
	}
	return employee.ShareResult{AssetID: asset.ID, ReleaseID: latest.ID, Version: latest.Version}, true
}

func (p employeeSharePublisher) writeDefinition(ctx context.Context, principal identity.Principal, value employee.Instance, workspace string, target assetlibrary.Scope, existing *assetlibrary.Asset) (employee.ShareResult, error) {
	content, err := employeeDefinitionContent(value, "1.0.0")
	if err != nil {
		return employee.ShareResult{}, err
	}
	var saved assetlibrary.Asset
	if existing == nil {
		saved, err = p.assets.Create(ctx, principal, assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindAgent, Name: "employee-" + value.EmployeeID, DisplayName: value.DisplayName, Content: content, Scope: target, WorkspaceID: workspace})
	} else {
		saved, err = p.assets.SaveDraft(ctx, principal, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: existing.ID, Scope: existing.Scope, TargetScope: target, WorkspaceID: workspace, DisplayName: value.DisplayName, Content: content, ExpectedRevision: existing.Revision})
	}
	if err != nil {
		if errors.Is(err, assetlibrary.ErrRevisionConflict) || errors.Is(err, assetlibrary.ErrNameExists) {
			return employee.ShareResult{}, employee.ErrRevisionConflict
		}
		return employee.ShareResult{}, employeeRoleError(err)
	}
	latest := latestSharedRelease(saved)
	if latest == nil {
		return employee.ShareResult{}, employee.ErrUnavailable
	}
	return employee.ShareResult{AssetID: saved.ID, ReleaseID: latest.ID, Version: latest.Version}, nil
}

// findDefinition 优先使用持久化指针；同步中断时按稳定名称恢复，也兼容旧 public 名称。
func (p employeeSharePublisher) findDefinition(ctx context.Context, principal identity.Principal, value employee.Instance, workspace string) (*assetlibrary.Asset, error) {
	if value.ShareAssetID != "" {
		asset, err := p.assets.Get(ctx, principal, value.ShareAssetID)
		if err == nil {
			return &asset, nil
		}
		if !errors.Is(err, assetlibrary.ErrNotFound) {
			return nil, err
		}
	}
	return p.findNamedDefinition(ctx, principal, "employee-"+value.EmployeeID, workspace)
}

func (p employeeSharePublisher) findNamedDefinition(ctx context.Context, principal identity.Principal, name, workspace string) (*assetlibrary.Asset, error) {
	var legacy *assetlibrary.Asset
	for _, scope := range []assetlibrary.Scope{assetlibrary.ScopeWorkspace, assetlibrary.ScopePublic} {
		list, err := p.assets.List(ctx, principal, assetlibrary.ListRequest{Scope: scope, WorkspaceID: workspace, Kind: assetlibrary.KindAgent})
		if err != nil {
			return nil, err
		}
		asset, scopedLegacy := employeeDefinitionsByName(list, name)
		if asset != nil {
			return asset, nil
		}
		if scopedLegacy != nil {
			legacy = scopedLegacy
		}
	}
	return legacy, nil
}

func employeeDefinitionsByName(values []assetlibrary.Asset, name string) (current, legacy *assetlibrary.Asset) {
	for i := range values {
		if values[i].Name == name {
			return &values[i], legacy
		}
		if values[i].Name == name+"-public" {
			legacy = &values[i]
		}
	}
	return nil, legacy
}

func latestSharedRelease(value assetlibrary.Asset) *assetlibrary.Release {
	for i := range value.Releases {
		if value.LatestVersion != "" && value.Releases[i].Version == value.LatestVersion {
			return &value.Releases[i]
		}
	}
	return nil
}

// sameEmployeeDefinition 只比较执行定义，忽略内部快照版本号。
func sameEmployeeDefinition(content json.RawMessage, value employee.Instance) bool {
	parsed, err := assetlibrary.ParseAgentContent(content)
	if err != nil || parsed.ManagedRole == nil {
		return false
	}
	left, err := json.Marshal(normalizedManagedRole(parsed.ManagedRole))
	if err != nil {
		return false
	}
	right, err := json.Marshal(normalizedManagedRole(employeeManagedRole(value)))
	return err == nil && bytes.Equal(left, right)
}

func normalizedManagedRole(value *assetlibrary.ManagedRoleSpec) *assetlibrary.ManagedRoleSpec {
	if value == nil {
		return nil
	}
	clone := *value
	clone.Version = ""
	return &clone
}

func employeeDefinitionContent(value employee.Instance, version string) ([]byte, error) {
	role := employeeManagedRole(value)
	if role == nil {
		return nil, employee.ErrInvalid
	}
	role.Version = version
	content, err := json.Marshal(role)
	if err != nil {
		return nil, employee.ErrInvalid
	}
	return content, nil
}
