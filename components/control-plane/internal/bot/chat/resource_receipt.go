package workspaceagent

import (
	"context"
	"encoding/json"
	"net/url"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	employee "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// ResourceEmployeeReader 读取真实员工实例并检查调用者权限。
type ResourceEmployeeReader interface {
	Get(context.Context, identity.Principal, string, employee.ExecutionScope) (employee.View, error)
}

// ResourceSkillReader 读取已有 Skill 工作区草稿。
type ResourceSkillReader interface {
	Get(context.Context, identity.Principal, skillworkspace.GetRequest) (skillworkspace.Draft, error)
}

// ResourceFlowReader 按工作区和名称读取真实 Flow 模板。
type ResourceFlowReader interface {
	Get(context.Context, string, string) (flowregistry.Definition, error)
}

// ResourceWorkNodeReader 读取工作区可见的 WorkNode 模板。
type ResourceWorkNodeReader interface {
	List(context.Context, string) ([]stageregistry.Definition, error)
}

// ResourceManagedAgentReader 读取工作区内的真实 Managed Agent 元数据并校验调用者权限。
type ResourceManagedAgentReader interface {
	GetManagedAgentOwner(context.Context, identity.Principal, string, string) (id, workspaceID, createdBy string, err error)
}

// ResourceReceiptVerifier 验证用户已经通过正式表单保存的资源，不信任客户端回执。
type ResourceReceiptVerifier struct {
	Employees     ResourceEmployeeReader
	ManagedAgents ResourceManagedAgentReader
	Assets        EmployeeDefinitionReader
	Skills        ResourceSkillReader
	Flows         ResourceFlowReader
	WorkNodes     ResourceWorkNodeReader
}

// VerifyActionReceipt 读取真实资源并返回服务端生成的安全链接。
func (v *ResourceReceiptVerifier) VerifyActionReceipt(ctx context.Context, p identity.Principal, proposal ActionProposal, result ActionResult) (ActionResult, error) {
	in, ok := validResourceReceiptRequest(v, p, proposal, result)
	if !ok {
		return ActionResult{}, ErrInvalid
	}
	var err error
	switch in.ResourceKind {
	case "employee":
		err = v.verifyEmployee(ctx, p, proposal.WorkspaceID, result.ResourceID)
	case "managed_agent":
		err = v.verifyManagedAgent(ctx, p, proposal.WorkspaceID, result.ResourceID)
	case "skill":
		err = v.verifySkill(ctx, p, proposal.WorkspaceID, result.ResourceID)
	case "flow", "worknode":
		if in.ResourceKind == "flow" {
			err = v.verifyFlow(ctx, proposal.WorkspaceID, result.ResourceID, p.SubjectID)
		} else {
			err = v.verifyWorkNode(ctx, proposal.WorkspaceID, result.ResourceID, p.SubjectID)
		}
		if err == nil {
			break
		}
		if receipt, ok := v.templateAssetReceipt(ctx, p, proposal.WorkspaceID, result.ResourceID, in.ResourceKind); ok {
			return receipt, nil
		}
	}
	if err != nil {
		return ActionResult{}, err
	}
	return ActionResult{ResourceKind: in.ResourceKind, ResourceID: result.ResourceID, Link: resourceReceiptLink(proposal.WorkspaceID, in.ResourceKind, result.ResourceID)}, nil
}

func (v *ResourceReceiptVerifier) templateAssetReceipt(ctx context.Context, p identity.Principal, ws, id, kind string) (ActionResult, bool) {
	if v.Assets == nil || v.verifyAsset(ctx, p, ws, id, kind) != nil {
		return ActionResult{}, false
	}
	return ActionResult{
		ResourceKind: kind,
		ResourceID:   id,
		Link:         "/w/" + url.PathEscape(ws) + "/marketplace/templates/" + url.PathEscape(id) + "?edit=1",
	}, true
}

func validResourceReceiptRequest(v *ResourceReceiptVerifier, p identity.Principal, proposal ActionProposal, result ActionResult) (ResourceProposalInput, bool) {
	var in ResourceProposalInput
	if v == nil || proposal.Kind != ActionResourceCreate || json.Unmarshal(proposal.Payload, &in) != nil || !validResourcePayload(in) {
		return in, false
	}
	return in, in.DraftID == proposal.ID && in.BaseRevision == 0 && proposal.ID != "" && result.ResourceKind == in.ResourceKind && proposal.UserID == p.SubjectID && p.CanAccessWorkspace(proposal.WorkspaceID)
}

func (v *ResourceReceiptVerifier) verifyEmployee(ctx context.Context, p identity.Principal, ws, id string) error {
	if v.Employees == nil {
		return ErrCapabilityUnavailable
	}
	value, err := v.Employees.Get(ctx, p, id, employee.ExecutionScope{WorkspaceID: ws})
	if err != nil {
		return err
	}
	if value.EmployeeID != id || value.Kind != employee.Professional || value.OwnerUserID != p.SubjectID || value.AuthoringWorkspaceID != ws {
		return ErrInvalid
	}
	return nil
}
func (v *ResourceReceiptVerifier) verifyManagedAgent(ctx context.Context, p identity.Principal, ws, id string) error {
	if v.ManagedAgents == nil {
		return ErrCapabilityUnavailable
	}
	gotID, gotWS, createdBy, err := v.ManagedAgents.GetManagedAgentOwner(ctx, p, ws, id)
	if err != nil {
		return err
	}
	if gotID != id || gotWS != ws || createdBy != p.SubjectID {
		return ErrInvalid
	}
	return nil
}
func (v *ResourceReceiptVerifier) verifyAsset(ctx context.Context, p identity.Principal, ws, id, kind string) error {
	if v.Assets == nil {
		return ErrCapabilityUnavailable
	}
	asset, err := v.Assets.Get(ctx, p, id)
	if err != nil {
		return err
	}
	if asset.ID != id || string(asset.Kind) != kind || !validAssetReceiptScope(string(asset.Scope)) || asset.AuthorUserID != p.SubjectID || asset.MaintenanceWorkspaceID != ws || asset.RegistryCapabilityID != "" || asset.Builtin {
		return ErrInvalid
	}
	return nil
}
func (v *ResourceReceiptVerifier) verifySkill(ctx context.Context, p identity.Principal, ws, id string) error {
	if v.Skills == nil {
		return ErrCapabilityUnavailable
	}
	value, err := v.Skills.Get(ctx, p, skillworkspace.GetRequest{WorkspaceID: ws, CapabilityID: id})
	if err != nil {
		return err
	}
	if value.ID != id || value.WorkspaceID != ws || value.OwnerUserID != p.SubjectID || !validTemplateReceiptScope(string(value.Scope)) {
		return ErrInvalid
	}
	return nil
}
func (v *ResourceReceiptVerifier) verifyFlow(ctx context.Context, ws, name, owner string) error {
	if v.Flows == nil {
		return ErrCapabilityUnavailable
	}
	value, err := v.Flows.Get(ctx, ws, name)
	if err != nil {
		return err
	}
	if value.Name != name || value.WorkspaceID != ws || value.CreatedBy != owner || !validTemplateReceiptScope(string(value.Scope)) {
		return ErrInvalid
	}
	return nil
}
func (v *ResourceReceiptVerifier) verifyWorkNode(ctx context.Context, ws, name, owner string) error {
	if v.WorkNodes == nil {
		return ErrCapabilityUnavailable
	}
	values, err := v.WorkNodes.List(ctx, ws)
	if err != nil {
		return err
	}
	for _, value := range values {
		if value.Name == name && value.WorkspaceID == ws && value.CreatedBy == owner && validTemplateReceiptScope(string(value.Scope)) {
			return nil
		}
	}
	return ErrInvalid
}
func validAssetReceiptScope(scope string) bool { return scope == "workspace" || scope == "public" }
func validTemplateReceiptScope(scope string) bool {
	return scope == "workspace_private" || scope == "public"
}

// resourceReceiptLink 只使用服务端读取的资源标识，避免采用客户端提供的链接。
func resourceReceiptLink(ws, kind, id string) string {
	base, target := "/w/"+url.PathEscape(ws), url.PathEscape(id)
	switch kind {
	case "employee":
		return base + "/my-ai?section=employees&employee=" + url.QueryEscape(id)
	case "managed_agent":
		return base + "/agents/managed/" + target
	case "skill":
		return base + "/marketplace/skills/" + target + "?edit=1"
	case "flow":
		return base + "/flows/" + target + "?mode=edit"
	case "worknode":
		return base + "/worknodes/" + target + "?mode=edit"
	default:
		return ""
	}
}
