package agentsservice

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library/mcpassetpolicy"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

// HubAgent 是已授权员工修订或存量 Hub 发布的执行定义，只能由服务端解析器产生。
type HubAgent struct {
	Instructions    string
	Model           string
	RuntimeID       string
	Capabilities    []automation.Capability
	MCPToolPolicies map[string]map[string]string
}

type HubAgents interface {
	Resolve(context.Context, iam.Principal, string, automation.AgentReference, string) (HubAgent, error)
}

// DirectNodeResolver 解析未绑定员工的直配节点模型与兼容执行器。
type DirectNodeResolver interface {
	ResolveDirect(ctx context.Context, workspace, modelRef, runtimeOverride string) (model string, runtimeID string, err error)
}

// resolveHubAgents 在发布、准入与派发时解析同一发布，保留角色引用和任务边界。
func (s *Service) resolveHubAgents(ctx context.Context, p iam.Principal, def automation.Definition) (automation.Definition, error) {
	executor, err := s.agentPrincipal(ctx, p, def)
	if err != nil {
		return automation.Definition{}, err
	}
	return s.resolveHubAgentsAs(ctx, executor, def)
}

func (s *Service) resolveHubAgentsAs(ctx context.Context, executor iam.Principal, def automation.Definition) (automation.Definition, error) {
	if s.Agents == nil {
		return automation.Definition{}, ErrUnavailable
	}
	def.Graph.WorkNodes = slices.Clone(def.Graph.WorkNodes)
	for index, node := range def.Graph.WorkNodes {
		resolved, err := s.resolveHubNode(ctx, executor, def.WorkspaceID, node)
		if err != nil {
			return automation.Definition{}, err
		}
		node = resolved
		def.Graph.WorkNodes[index] = node
	}
	return def, nil
}

func validAgentReference(ref *automation.AgentReference) bool {
	if ref == nil {
		return false
	}
	if ref.EmployeeID != "" {
		return strings.TrimSpace(ref.EmployeeID) == ref.EmployeeID && len(ref.EmployeeID) <= 200 && ref.EmployeeRevision > 0 && ref.AssetID == "" && ref.ReleaseID == "" && ref.Version == "" && ref.Digest == ""
	}
	return ref.EmployeeRevision == 0 && ref.AssetID != "" && ref.ReleaseID != "" && ref.Version != "" && ref.Digest != ""
}

// validateNodeReferences 校验员工引用格式以及直配节点的能力引用格式。
func validateNodeReferences(nodes []automation.Node) error {
	for _, node := range nodes {
		if node.MCPToolPolicies != nil {
			return ErrInvalid
		}
		if node.AgentRef != nil {
			if !validAgentReference(node.AgentRef) {
				return ErrInvalid
			}
			continue
		}
		selectedMCP := make(map[string]struct{}, len(node.Capabilities))
		for _, raw := range node.Capabilities {
			ref, err := automation.ParseCapabilityRef(raw)
			if err != nil || (ref.Kind != automation.CapabilitySkill && ref.Kind != automation.CapabilityMCP) {
				return ErrInvalid
			}
			if ref.Kind == automation.CapabilityMCP {
				selectedMCP[raw] = struct{}{}
			}
		}
		for raw, tools := range node.MCPAllowedTools {
			if _, ok := selectedMCP[raw]; !ok || tools == nil {
				return ErrInvalid
			}
			if err := artifactruntime.ValidateAllowedTools(tools); err != nil {
				return ErrInvalid
			}
		}
	}
	return nil
}

func verifyAgentCapabilities(def automation.Definition, locks []automation.Capability) error {
	byRef := map[string]automation.Capability{}
	for _, lock := range locks {
		byRef[lock.Ref] = lock
	}
	for _, node := range def.Graph.WorkNodes {
		for _, capability := range node.AgentCapabilities {
			locked, found := byRef[capability.Ref]
			if !found || locked.SHA256 != capability.SHA256 || locked.Kind != capability.Kind {
				return refuse(CodeCapabilityUnresolved, node.ID, capability.Ref)
			}
		}
	}
	return nil
}

// clearAgentExecution 保留作者配置并清空服务端派生的执行字段，防止提交覆盖运行快照。
func clearAgentExecution(def automation.Definition) automation.Definition {
	def.Graph.WorkNodes = slices.Clone(def.Graph.WorkNodes)
	for index, node := range def.Graph.WorkNodes {
		node.RolePrompt, node.Prompt, node.ModelMode, node.RuntimeID, node.FallbackModel = "", "", "", "", ""
		node.AgentCapabilities = nil
		node.MCPToolPolicies = nil
		node.Approval = nil
		if node.AgentRef != nil {
			node.Model = ""
			node.Capabilities = nil
			node.MCPAllowedTools = nil
		} else {
			node.Model = strings.TrimSpace(node.Model)
			node.Capabilities = slices.Clone(node.Capabilities)
			node.MCPAllowedTools = cloneMCPAllowedTools(node.MCPAllowedTools)
		}
		def.Graph.WorkNodes[index] = node
	}
	return def
}

func cloneNotificationRules(rules []automation.Notification) []automation.Notification {
	result := slices.Clone(rules)
	for index := range result {
		result[index].Export = maps.Clone(result[index].Export)
		result[index].Events = slices.Clone(result[index].Events)
	}
	return result
}

// agentPrincipal 对平台命令使用请求者；其它流程使用发布时绑定的主体，两者均需当前写权限。
func (s *Service) agentPrincipal(ctx context.Context, caller iam.Principal, def automation.Definition) (iam.Principal, error) {
	if !allowed(caller, def.WorkspaceID, true) || def.RunAs == "" {
		return iam.Principal{}, ErrForbidden
	}
	if def.RunAs == caller.SubjectID {
		return caller, nil
	}
	if s.Principals == nil {
		return iam.Principal{}, ErrUnavailable
	}
	executor, err := s.Principals(ctx, def.RunAs)
	if err != nil {
		return iam.Principal{}, err
	}
	if !allowed(executor, def.WorkspaceID, true) {
		return iam.Principal{}, ErrForbidden
	}
	return executor, nil
}

func (s *Service) resolveHubNode(ctx context.Context, executor iam.Principal, workspace string, node automation.Node) (automation.Node, error) {
	if strings.TrimSpace(node.Task) == "" {
		return automation.Node{}, fmt.Errorf("%w: node %s requires a task", ErrInvalid, node.ID)
	}
	if node.AgentRef == nil {
		return s.resolveDirectNode(ctx, executor, workspace, node)
	}
	if !validAgentReference(node.AgentRef) {
		return automation.Node{}, fmt.Errorf("%w: node %s requires a valid agentRef", ErrInvalid, node.ID)
	}
	agent, err := s.Agents.Resolve(ctx, executor, workspace, *node.AgentRef, node.RuntimeOverride)
	if err != nil {
		return automation.Node{}, err
	}
	if agent.Instructions == "" || agent.Model == "" || agent.RuntimeID == "" {
		return automation.Node{}, fmt.Errorf("%w: node %s Agent Hub model or CLI is unavailable", ErrInvalid, node.ID)
	}
	node.RolePrompt, node.Prompt = agent.Instructions, node.Task
	node.Model, node.RuntimeID, node.ModelMode, node.FallbackModel = agent.Model, agent.RuntimeID, "fixed", ""
	node.Capabilities, node.AgentCapabilities = []string{}, slices.Clone(agent.Capabilities)
	node.MCPToolPolicies = mcpassetpolicy.CloneBindings(agent.MCPToolPolicies)
	for _, capability := range agent.Capabilities {
		node.Capabilities = append(node.Capabilities, capability.Ref)
	}

	return node, nil
}

func (s *Service) resolveDirectNode(ctx context.Context, executor iam.Principal, workspace string, node automation.Node) (automation.Node, error) {
	if err := validateNodeReferences([]automation.Node{node}); err != nil {
		return automation.Node{}, err
	}
	direct, ok := s.Agents.(DirectNodeResolver)
	if !ok {
		return automation.Node{}, fmt.Errorf("%w: node %s requires an Agent reference or direct resolver", ErrInvalid, node.ID)
	}
	model, runtimeID, err := direct.ResolveDirect(ctx, workspace, strings.TrimSpace(node.Model), node.RuntimeOverride)
	if err != nil {
		return automation.Node{}, err
	}
	if model == "" || runtimeID == "" {
		return automation.Node{}, fmt.Errorf("%w: node %s direct model or CLI is unavailable", ErrInvalid, node.ID)
	}
	agentCaps, err := s.resolveDirectCapabilities(ctx, executor, workspace, node)
	if err != nil {
		return automation.Node{}, err
	}
	node.RolePrompt, node.Prompt = "", node.Task
	node.Model, node.RuntimeID, node.ModelMode, node.FallbackModel = model, runtimeID, "fixed", ""
	node.Capabilities = slices.Clone(node.Capabilities)
	node.MCPAllowedTools = cloneMCPAllowedTools(node.MCPAllowedTools)
	node.AgentCapabilities = agentCaps
	node.MCPToolPolicies = nil
	return node, nil
}

func cloneMCPAllowedTools(allowed map[string][]string) map[string][]string {
	if len(allowed) == 0 {
		return nil
	}
	out := make(map[string][]string, len(allowed))
	for k, v := range allowed {
		if v == nil {
			continue
		}
		cloned := make([]string, len(v))
		copy(cloned, v)
		out[k] = cloned
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (s *Service) resolveDirectCapabilities(ctx context.Context, executor iam.Principal, workspace string, node automation.Node) ([]automation.Capability, error) {
	if len(node.Capabilities) == 0 {
		return nil, nil
	}
	if s.Capabilities == nil {
		return nil, ErrUnavailable
	}
	caps := make([]automation.Capability, 0, len(node.Capabilities))
	for _, raw := range node.Capabilities {
		ref, err := automation.ParseCapabilityRef(raw)
		if err != nil || (ref.Kind != automation.CapabilitySkill && ref.Kind != automation.CapabilityMCP) {
			return nil, refuse(CodeCapabilityUnresolved, node.ID, raw)
		}
		resolved, err := s.Capabilities.ResolveCapability(ctx, executor, workspace, ref)
		if err != nil {
			switch {
			case errors.Is(err, environmentconfig.ErrForbidden):
				return nil, ErrForbidden
			case errors.Is(err, environmentconfig.ErrInvalid), errors.Is(err, environmentconfig.ErrNotFound):
				return nil, refuse(CodeCapabilityUnresolved, node.ID, raw)
			default:
				return nil, ErrUnavailable
			}
		}
		caps = append(caps, automation.Capability{Kind: ref.Kind, Ref: raw, SHA256: resolved.Digest, Name: resolved.Name})
	}
	return caps, nil
}

type PublishedAgentResolver interface {
	Resolve(ctx context.Context, principal iam.Principal, workspace, agentID string, version uint64, newBinding bool) (PublishedAgentSpec, error)
}

type PublishedAgentSpec struct {
	ExecutionDigest    string
	RolePrompt         string
	Model              string
	RuntimeID          string
	Protocol           string
	EnvironmentID      string
	RequireEnvironment bool
	ImageTemplateID    string
	ImageDigest        string
	Capabilities       []automation.Capability
	MCPAllowedTools    map[string][]string
	MCPToolPolicies    map[string]map[string]string
}

type ManagedAgentError struct {
	Code   string `json:"code"`
	NodeID string `json:"nodeId,omitempty"`
	cause  error
}

func (e *ManagedAgentError) Error() string {
	if e.NodeID != "" {
		return e.Code + " node=" + e.NodeID
	}
	return e.Code
}

func (e *ManagedAgentError) Unwrap() error { return e.cause }

func ManagedAgentInlineFields(node string) error {
	return managedRefusal("managed_agent_inline_fields", node, ErrInvalid)
}

func managedRefusal(code, node string, cause error) error {
	return &ManagedAgentError{Code: "cowork." + code, NodeID: node, cause: cause}
}

func (s *Service) requiresManagedAuthoring() bool {
	return s.RequireManagedAgents || s.PublishedAgents != nil
}

func (s *Service) validateAuthoringVersion(def automation.Definition) error {
	switch def.AuthoringVersion {
	case 0:
		if s.requiresManagedAuthoring() {
			return managedRefusal("managed_agent_conversion_required", "", ErrInvalid)
		}
		for _, node := range def.Graph.WorkNodes {
			if node.ManagedAgentRef != nil {
				return managedRefusal("authoring_version_required", node.ID, ErrInvalid)
			}
		}
	case automation.ManagedAgentAuthoring:
		return validateManagedAuthoring(def, false)
	default:
		return managedRefusal("invalid_authoring_version", "", ErrInvalid)
	}
	return nil
}

func validateManagedAuthoring(def automation.Definition, requireBindings bool) error {
	for _, node := range def.Graph.WorkNodes {
		if err := validateManagedAuthorNode(node, requireBindings); err != nil {
			return err
		}
	}
	return nil
}

func validateManagedAuthorNode(node automation.Node, requireBinding bool) error {
	if !node.IsManagedAuthoring() {
		return ManagedAgentInlineFields(node.ID)
	}
	if node.ManagedAgentRef != nil && !node.ManagedAgentRef.Valid() {
		return managedRefusal("invalid_managed_agent_reference", node.ID, ErrInvalid)
	}
	for _, variable := range node.Environment {
		if variable.ValueFromSystemEnv != "" {
			return managedRefusal("managed_agent_system_environment_forbidden", node.ID, ErrInvalid)
		}
	}
	if requireBinding && node.ManagedAgentRef == nil {
		return managedRefusal("managed_agent_binding_required", node.ID, ErrInvalid)
	}
	if requireBinding && strings.TrimSpace(node.Task) == "" {
		return managedRefusal("managed_agent_task_required", node.ID, ErrInvalid)
	}
	return nil
}

func (s *Service) resolvePublishedAgent(ctx context.Context, p iam.Principal, workspace string, node automation.Node, newBinding bool) (PublishedAgentSpec, error) {
	if s.PublishedAgents == nil {
		return PublishedAgentSpec{}, managedRefusal("managed_agent_unavailable", node.ID, ErrUnavailable)
	}
	ref := node.ManagedAgentRef
	spec, err := s.PublishedAgents.Resolve(ctx, p, workspace, ref.AgentID, ref.Version, newBinding)
	switch {
	case err == nil:
		return spec, nil
	case errors.Is(err, ErrForbidden):
		return PublishedAgentSpec{}, managedRefusal("managed_agent_forbidden", node.ID, ErrForbidden)
	case errors.Is(err, ErrNotFound):
		return PublishedAgentSpec{}, managedRefusal("managed_agent_version_not_found", node.ID, ErrNotFound)
	case errors.Is(err, ErrConflict):
		return PublishedAgentSpec{}, managedRefusal("managed_agent_version_conflict", node.ID, ErrConflict)
	case errors.Is(err, ErrInvalid):
		return PublishedAgentSpec{}, managedRefusal("managed_agent_not_usable", node.ID, ErrInvalid)
	default:
		return PublishedAgentSpec{}, managedRefusal("managed_agent_unavailable", node.ID, ErrUnavailable)
	}
}

func (s *Service) publishedLocks(ctx context.Context, def automation.Definition) (map[string]automation.ManagedAgentReference, error) {
	if s.Store == nil {
		return nil, nil
	}
	prior, err := s.Store.LatestRevision(ctx, def.WorkspaceID, def.ID)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if prior.Schema != automation.ManagedAgentVersion || prior.Definition.RunAs != def.RunAs {
		return nil, nil
	}
	if err := automation.Verify(prior); err != nil {
		return nil, ErrConflict
	}
	locks := make(map[string]automation.ManagedAgentReference, len(prior.Definition.Graph.WorkNodes))
	for _, n := range prior.Definition.Graph.WorkNodes {
		locks[n.ID] = *n.ManagedAgentRef
	}
	return locks, nil
}

type managedResolutionKey struct {
	ref        automation.ManagedAgentReference
	newBinding bool
}

func (s *Service) resolveManagedBindings(ctx context.Context, p iam.Principal, def automation.Definition, prior map[string]automation.ManagedAgentReference) (map[string]PublishedAgentSpec, error) {
	cache := map[managedResolutionKey]PublishedAgentSpec{}
	specs := make(map[string]PublishedAgentSpec, len(def.Graph.WorkNodes))
	for _, node := range def.Graph.WorkNodes {
		if node.ManagedAgentRef == nil {
			continue
		}
		key := managedResolutionKey{ref: *node.ManagedAgentRef, newBinding: prior[node.ID] != *node.ManagedAgentRef}
		spec, found := cache[key]
		if !found {
			var err error
			spec, err = s.resolvePublishedAgent(ctx, p, def.WorkspaceID, node, key.newBinding)
			if err != nil {
				return nil, err
			}
			cache[key] = spec
		}
		specs[node.ID] = spec
	}
	return specs, nil
}
