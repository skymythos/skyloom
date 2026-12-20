package cowork

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library/mcpassetpolicy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

// HubAgents resolves Agent Hub releases and owned Employee instances for automation nodes.
type HubAgents struct {
	Employees interface {
		Get(context.Context, iam.Principal, string, employee.ExecutionScope) (employee.View, error)
	}
	Models *llmgateway.Registry
	Roles  interface {
		PublishedManagedRelease(context.Context, iam.Principal, string, string, string) (collaboration.AgentLock, error)
	}
	RoleFromEmployee func(employee.Instance) *assetlibrary.ManagedRoleSpec
}

// Resolve 直接使用Hub固定发布与当前角色授权，不创建员工或继承个人凭据。
func (a HubAgents) Resolve(ctx context.Context, p iam.Principal, workspace string, ref automation.AgentReference, runtimeOverride string) (agentsservice.HubAgent, error) {
	if a.Models == nil {
		return agentsservice.HubAgent{}, agentsservice.ErrUnavailable
	}
	role, err := a.selectedRole(ctx, p, workspace, ref)
	if err != nil {
		return agentsservice.HubAgent{}, err
	}
	agent, err := hubAgentModel(role)
	if err != nil {
		return agentsservice.HubAgent{}, err
	}
	runtimeID, err := a.resolveWorkspaceRuntime(ctx, workspace, agent.Model, runtimeOverride)
	if err != nil {
		return agentsservice.HubAgent{}, err
	}
	agent.RuntimeID = runtimeID
	agent.Instructions = role.Instructions
	agent.Capabilities, err = hubCapabilities(role.CapabilityRefs)
	agent.MCPToolPolicies = mcpassetpolicy.CloneBindings(role.MCPToolPolicies)
	if err != nil {
		return agentsservice.HubAgent{}, err
	}
	return agent, nil
}

// ResolveDirect 解析直配节点的模型与兼容执行器；未显式指定模型时自动选择工作区首个可用模型。
func (a HubAgents) ResolveDirect(ctx context.Context, workspace, modelRef, runtimeOverride string) (string, string, error) {
	if a.Models == nil {
		return "", "", agentsservice.ErrUnavailable
	}
	selected := strings.TrimSpace(modelRef)
	if selected == "" {
		available, err := a.Models.ListWorkspaceModels(ctx, workspace)
		if err != nil {
			if errors.Is(err, llmgateway.ErrInvalid) {
				return "", "", agentsservice.ErrInvalid
			}
			return "", "", agentsservice.ErrUnavailable
		}
		if len(available) == 0 {
			return "", "", agentsservice.ErrModelCredential
		}
		selected = available[0].Key
	}
	runtimeID, err := a.resolveWorkspaceRuntime(ctx, workspace, selected, runtimeOverride)
	if err != nil {
		return "", "", err
	}
	return selected, runtimeID, nil
}

func (a HubAgents) resolveWorkspaceRuntime(ctx context.Context, workspace, modelKey, runtimeOverride string) (string, error) {
	gateway, model, parseErr := automation.ParseModelKey(modelKey)
	if parseErr != nil {
		return "", agentsservice.ErrInvalid
	}
	resolved, modelErr := a.Models.ResolveWorkspaceModel(ctx, workspace, llmgateway.ModelRef{GatewayID: gateway, Model: model})
	if modelErr != nil {
		return "", agentsservice.ErrModelCredential
	}
	return agentRuntime(resolved, runtimeOverride)
}

func hubAgentModel(role *assetlibrary.ManagedRoleSpec) (agentsservice.HubAgent, error) {
	if role.DefaultModel == nil {
		return agentsservice.HubAgent{}, fmt.Errorf("%w: configure the Agent model", agentsservice.ErrInvalid)
	}
	model := role.DefaultModel
	return agentsservice.HubAgent{Model: model.GatewayID + "::" + model.Model}, nil
}

func hubCapabilities(refs []assetlibrary.ManagedCapabilityReference) ([]automation.Capability, error) {
	capabilities := []automation.Capability{}
	for _, capability := range refs {
		if capability.AssetID == "" {
			return nil, fmt.Errorf("%w: Agent Hub capability requires a Marketplace asset ID", agentsservice.ErrInvalid)
		}
		digest := strings.TrimPrefix(capability.Digest, "sha256:")
		decoded, err := hex.DecodeString(digest)
		if err != nil || len(decoded) != 32 || digest == capability.Digest {
			return nil, agentsservice.ErrInvalid
		}
		capabilities = append(capabilities, automation.Capability{Kind: capability.Kind, Ref: capability.Kind + "/" + capability.AssetID + "@" + capability.Version, SHA256: digest, Name: capability.Name})
	}
	return capabilities, nil
}

func hubReleaseError(err error) error {
	if errors.Is(err, collaboration.ErrForbidden) || errors.Is(err, collaboration.ErrAgentUnavailable) || errors.Is(err, assetlibrary.ErrForbidden) || errors.Is(err, assetlibrary.ErrNotFound) {
		return fmt.Errorf("%w: Agent Hub release unavailable", agentsservice.ErrForbidden)
	}
	return agentsservice.ErrUnavailable
}

func (a HubAgents) publishedRole(ctx context.Context, p iam.Principal, workspace string, ref automation.AgentReference) (*assetlibrary.ManagedRoleSpec, error) {
	if a.Roles == nil {
		return nil, agentsservice.ErrUnavailable
	}
	lock, err := a.Roles.PublishedManagedRelease(ctx, p, workspace, ref.AssetID, ref.ReleaseID)
	if err != nil {
		return nil, hubReleaseError(err)
	}
	if lock.ManagedRole == nil || lock.ReleaseDigest != ref.Digest || lock.ReleaseVersion != ref.Version {
		return nil, agentsservice.ErrConflict
	}
	return lock.ManagedRole, nil
}

// agentRuntime 只覆盖这一步的执行器，不改变 Hub 模型或已冻结 Run 的绑定。
func agentRuntime(model llmgateway.ResolvedModel, override string) (string, error) {
	if override == "" {
		runtimeID, supported := llmgateway.SelectAgentRuntime(model.SupportedProtocols, model.ContextWindowTokens, model.MaxOutputTokens)
		if !supported {
			return "", agentsservice.ErrInvalid
		}
		return runtimeID, nil
	}
	if override != strings.TrimSpace(override) || agentruntime.RequiresTokenCapacities(override) && (model.ContextWindowTokens <= 0 || model.MaxOutputTokens <= 0) {
		return "", agentsservice.ErrInvalid
	}
	if _, err := modelForRuntime(model, override); err != nil {
		return "", agentsservice.ErrInvalid
	}
	return override, nil
}

// selectedRole 对新引用核对员工所有权及修订，只取定义；执行凭据继续由工作区模型和绑定环境提供。
func (a HubAgents) selectedRole(ctx context.Context, p iam.Principal, workspace string, ref automation.AgentReference) (*assetlibrary.ManagedRoleSpec, error) {
	if ref.EmployeeID == "" {
		return a.publishedRole(ctx, p, workspace, ref)
	}
	if a.Employees == nil {
		return nil, agentsservice.ErrUnavailable
	}
	value, err := a.Employees.Get(ctx, p, ref.EmployeeID, employee.ExecutionScope{WorkspaceID: workspace})
	if err != nil {
		return nil, employeeError(err)
	}
	if err := validateEmployeeRole(value, p.SubjectID, ref.EmployeeRevision); err != nil {
		return nil, err
	}
	if a.RoleFromEmployee == nil {
		return nil, agentsservice.ErrUnavailable
	}
	return a.RoleFromEmployee(value.Instance), nil
}

func validateEmployeeRole(value employee.View, ownerID string, expectedRevision uint64) error {
	if value.OwnerUserID != ownerID || value.Kind != employee.Professional || value.Lifecycle != employee.Active || value.Configuration == nil {
		return agentsservice.ErrForbidden
	}
	if value.Revision != expectedRevision {
		return agentsservice.ErrConflict
	}
	if strings.TrimSpace(value.Configuration.Instructions) == "" {
		return agentsservice.ErrInvalid
	}
	return nil
}

func employeeError(err error) error {
	if errors.Is(err, employee.ErrForbidden) || errors.Is(err, employee.ErrNotFound) || errors.Is(err, employee.ErrNotReady) {
		return agentsservice.ErrForbidden
	}
	if errors.Is(err, employee.ErrRevisionConflict) {
		return agentsservice.ErrConflict
	}
	return agentsservice.ErrUnavailable
}
