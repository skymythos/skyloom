package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

// Admission failure codes. They are stable identifiers: the HTTP layer returns
// them in cowork.invalid, the event queue writes them onto the route failure
// and the worker writes them onto Run.failure.
const (
	CodeEnvironmentRequired       = "environment_required"
	CodeEnvironmentNotFound       = "environment_not_found"
	CodeEnvironmentForbidden      = "environment_forbidden"
	CodeCapabilityUnresolved      = "capability.unresolved"
	CodeEnvironmentValueMissing   = "environment_value_missing"
	CodeEnvironmentMCPValues      = "environment_mcp_values_missing"
	CodeEnvironmentMCPUnavailable = "environment_mcp_invalid"
	CodeEnvironmentMCPNamespace   = "environment_mcp_namespace_conflict"
)

// AdmissionError is a structured Run admission or dispatch refusal. It wraps
// ErrInvalid so existing callers keep their 400 / rejected classification while
// the code stays machine readable.
type AdmissionError struct {
	Code   string `json:"code"`
	NodeID string `json:"nodeId,omitempty"`
	Detail string `json:"detail,omitempty"`
}

func (e *AdmissionError) Error() string {
	parts := []string{e.Code}
	if e.NodeID != "" {
		parts = append(parts, "node="+e.NodeID)
	}
	if e.Detail != "" {
		parts = append(parts, e.Detail)
	}
	return "Cowork run admission refused: " + strings.Join(parts, " ")
}
func (e *AdmissionError) Unwrap() error { return ErrInvalid }

func environmentSnapshotID(snapshot *automation.RunEnvironment) string {
	if snapshot == nil {
		return ""
	}
	return snapshot.EnvironmentID
}

func refuse(code, node, detail string) error {
	return &AdmissionError{Code: code, NodeID: node, Detail: detail}
}

// Environments freezes an Environment capability list, reads its platform
// values and renders its MCP releases. environmentconfig.Service satisfies it.
type Environments interface {
	ResolveEnvironmentCapabilities(context.Context, iam.Principal, string) (environmentconfig.Environment, error)
	ResolveEnvironmentValues(context.Context, iam.Principal, string, []string) (map[string]string, []string, error)
	ResolveRuntime(context.Context, iam.Principal, string, string, *artifactruntime.Selection) (artifactruntime.Payload, error)
	Preview(context.Context, iam.Principal, environmentconfig.ResolveRequest) (environmentconfig.Preview, error)
}

// nodeNeedsEnvironment 报告节点是否选择了环境的能力，或读取环境的值。
func nodeNeedsEnvironment(node automation.Node) bool {
	if len(node.Capabilities) > 0 {
		return true
	}
	for _, variable := range node.Environment {
		if variable.ValueFromEnvironment != "" {
			return true
		}
	}
	return false
}

// environmentValueKeys lists every distinct valueFromEnvironment key of nodes.
func environmentValueKeys(nodes []automation.Node) []string {
	seen := map[string]bool{}
	keys := []string{}
	for _, node := range nodes {
		for _, variable := range node.Environment {
			if variable.ValueFromEnvironment == "" || seen[variable.ValueFromEnvironment] {
				continue
			}
			seen[variable.ValueFromEnvironment] = true
			keys = append(keys, variable.ValueFromEnvironment)
		}
	}
	sort.Strings(keys)
	return keys
}

// admitOne 准入一个环境并冻结它的快照。nodes 是使用这个环境的节点，它们读取的值必须都已配置。
// 只复核节点实际选择的能力，环境中其他可用能力不会自动启用。
func (s *Service) admitOne(ctx context.Context, p iam.Principal, def automation.Definition, environmentID string, nodes []automation.Node) (*automation.RunEnvironment, error) {
	if s.Environments == nil {
		return nil, ErrUnavailable
	}
	environment, err := s.Environments.ResolveEnvironmentCapabilities(ctx, p, environmentID)
	if err != nil {
		return nil, environmentFailure(err, environmentID)
	}
	if err = environmentOwner(def.WorkspaceID, environment); err != nil {
		return nil, err
	}
	if err = s.checkEnvironmentConfiguration(ctx, p, def.WorkspaceID, environmentID, nodes); err != nil {
		return nil, err
	}
	return environmentSnapshot(environment, nodes), nil
}

// checkEnvironmentConfiguration 检查实际使用的能力及变量，不冻结或保存凭据。
func (s *Service) checkEnvironmentConfiguration(ctx context.Context, p iam.Principal, workspaceID, environmentID string, nodes []automation.Node) error {
	environment, err := s.Environments.ResolveEnvironmentCapabilities(ctx, p, environmentID)
	if err != nil {
		return environmentFailure(err, environmentID)
	}
	if err = checkEnvironmentMembership(environment, nodes); err != nil {
		return err
	}
	if err = s.checkEnvironmentNamespaces(ctx, p, workspaceID, environmentID, nodes); err != nil {
		return err
	}
	if err = s.checkEnvironmentValues(ctx, p, environmentID, nodes); err != nil {
		return err
	}
	return s.checkEnvironmentTemplates(ctx, p, workspaceID, environmentID, nodes)
}

func checkEnvironmentMembership(environment environmentconfig.Environment, nodes []automation.Node) error {
	for _, node := range nodes {
		selected := []automation.CapabilityRef{}
		for _, raw := range node.Capabilities {
			ref, err := automation.ParseCapabilityRef(raw)
			if err != nil {
				return refuse(CodeCapabilityUnresolved, node.ID, raw)
			}
			selected = append(selected, ref)
		}
		if err := environmentconfig.CheckEnvironmentCapabilities(environment, selected); err != nil {
			if errors.Is(err, environmentconfig.ErrForbidden) {
				return refuse(CodeEnvironmentForbidden, node.ID, environment.ID+": selected capability unavailable")
			}
			return environmentFailure(err, environment.ID)
		}
	}
	return nil
}

func (s *Service) checkEnvironmentTemplates(ctx context.Context, p iam.Principal, workspaceID, environmentID string, nodes []automation.Node) error {
	seen := map[string]bool{}
	for _, node := range nodes {
		for _, raw := range node.Capabilities {
			if seen[raw] {
				continue
			}
			seen[raw] = true
			if err := s.checkEnvironmentTemplate(ctx, p, workspaceID, environmentID, node.ID, raw); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) checkEnvironmentTemplate(ctx context.Context, p iam.Principal, workspaceID, environmentID, nodeID, raw string) error {
	ref, err := automation.ParseCapabilityRef(raw)
	if err != nil {
		return refuse(CodeCapabilityUnresolved, nodeID, raw)
	}
	if ref.Kind != automation.CapabilityMCP && ref.Kind != automation.CapabilitySkill {
		return nil
	}
	kind, code := environmentconfig.ArtifactMCP, CodeEnvironmentMCPValues
	if ref.Kind == automation.CapabilitySkill {
		kind, code = environmentconfig.ArtifactSkill, CodeEnvironmentValueMissing
	}
	preview, err := s.Environments.Preview(ctx, p, environmentconfig.ResolveRequest{ArtifactKind: kind, ArtifactID: ref.AssetID, ArtifactVersion: ref.Version, TemplateVersion: ref.Version, WorkspaceID: workspaceID, EnvironmentID: environmentID})
	if err != nil {
		return environmentFailure(err, environmentID)
	}
	if !preview.Ready {
		return refuse(code, nodeID, raw+": "+strings.Join(preview.MissingKeys, ","))
	}
	return nil
}

// checkEnvironmentValues 确认节点读取的环境值都已配置。
func (s *Service) checkEnvironmentValues(ctx context.Context, p iam.Principal, environmentID string, nodes []automation.Node) error {
	keys := environmentValueKeys(nodes)
	if len(keys) == 0 {
		return nil
	}
	_, missing, err := s.Environments.ResolveEnvironmentValues(ctx, p, environmentID, keys)
	if err != nil {
		return environmentFailure(err, environmentID)
	}
	if len(missing) > 0 {
		return refuse(CodeEnvironmentValueMissing, "", strings.Join(missing, ","))
	}
	return nil
}

// environmentOwner 要求 Automation 使用本工作区的环境；个人和平台环境即使可读也不能参与运行。
func environmentOwner(workspaceID string, environment environmentconfig.Environment) error {
	if workspaceID == "" || environment.OwnerUserID != "" || environment.WorkspaceID != workspaceID {
		return refuse(CodeEnvironmentScope, "", environment.ID)
	}
	return nil
}

// environmentSnapshot 记录环境版本和节点已锁定的能力，不读取环境的存量能力清单。
func environmentSnapshot(environment environmentconfig.Environment, nodes []automation.Node) *automation.RunEnvironment {
	snapshot := automation.RunEnvironment{EnvironmentID: environment.ID, Revision: environment.Revision, Capabilities: []automation.EnvironmentCapability{}}
	seen := map[string]bool{}
	for _, node := range nodes {
		for _, capability := range node.AgentCapabilities {
			if !seen[capability.Ref] {
				seen[capability.Ref] = true
				snapshot.Capabilities = append(snapshot.Capabilities, automation.EnvironmentCapability{Kind: capability.Kind, Name: capability.Name, Ref: capability.Ref, Digest: capability.SHA256, WorkspaceID: environment.WorkspaceID})
			}
		}
	}
	return &snapshot
}

// mcpRelease 返回 MCP 能力的资产 ID 和版本。Marketplace 引用和旧格式 <资产 ID>@<版本> 都可以。
func mcpRelease(raw string) (string, string, bool) {
	if ref, err := automation.ParseCapabilityRef(raw); err == nil {
		return ref.AssetID, ref.Version, ref.Kind == automation.CapabilityMCP
	}
	assetID, version, ok := strings.Cut(raw, "@")
	return assetID, version, ok && assetID != "" && version != ""
}

// environmentFailure separates a refusal the caller must fix from a dependency
// that may recover. Only the former becomes an AdmissionError.
func environmentFailure(err error, environmentID string) error {
	switch {
	case errors.Is(err, environmentconfig.ErrNotFound):
		return refuse(CodeEnvironmentNotFound, "", environmentID)
	case errors.Is(err, environmentconfig.ErrForbidden):
		return refuse(CodeEnvironmentForbidden, "", environmentID)
	case errors.Is(err, environmentconfig.ErrInvalid):
		return fmt.Errorf("%w: environment %s", ErrInvalid, environmentID)
	}
	return ErrUnavailable
}

// renderMCP 复用运行时解析：按 Run 和环境冻结源快照，Gateway 凭据与策略仍读取当前状态。
func (s *Service) renderMCP(ctx context.Context, p iam.Principal, run automation.Run, environmentID string, capability automation.EnvironmentCapability) (automation.MCPEndpoint, error) {
	return s.renderMCPWithScope(ctx, p, run, environmentID, capability, nil, nil)
}

func (s *Service) renderMCPWithScope(ctx context.Context, p iam.Principal, run automation.Run, environmentID string, capability automation.EnvironmentCapability, allowedTools []string, policies map[string]string) (automation.MCPEndpoint, error) {
	assetID, version, ok := mcpRelease(capability.Ref)
	if !ok {
		return automation.MCPEndpoint{}, refuse(CodeCapabilityUnresolved, "", capability.Ref)
	}
	payload, err := s.Environments.ResolveRuntime(ctx, p, run.WorkspaceID, mcpUseIDScoped(run, environmentID, capability.Ref, allowedTools), &artifactruntime.Selection{
		EnvironmentID: environmentID,
		Artifacts: []artifactruntime.Binding{{
			Kind:            "mcp",
			ID:              assetID,
			Version:         version,
			TemplateVersion: version,
			AllowedTools:    cloneAllowedTools(allowedTools),
			MCPToolPolicies: policies, EnforceMCPToolPolicies: true,
		}},
	})
	if err != nil {
		if errors.Is(err, environmentconfig.ErrMissingKeys) {
			return automation.MCPEndpoint{}, refuse(CodeEnvironmentMCPValues, "", capability.Ref)
		}
		return automation.MCPEndpoint{}, environmentFailure(err, environmentID)
	}
	if len(payload.Configurations) != 1 {
		return automation.MCPEndpoint{}, refuse(CodeEnvironmentMCPUnavailable, "", capability.Ref)
	}
	endpoint, ok := renderedMCPEndpoint(s.MCPPolicy, capability, payload.Configurations[0].Content)
	if !ok {
		return automation.MCPEndpoint{}, refuse(CodeEnvironmentMCPUnavailable, "", capability.Ref)
	}
	s.recordPlaintextCredentials(ctx, run, endpoint)
	return endpoint, nil
}

func cloneAllowedTools(tools []string) []string {
	if tools == nil {
		return nil
	}
	out := make([]string, len(tools))
	copy(out, tools)
	return out
}

// renderedMCPEndpoint 将已解析的 MCP 地址与请求头转为 Run 执行请求，名称取环境中锁定的能力名。
// 地址仍须通过端点策略；绑定由环境服务解析，请求头中的实际值不再按字符串外观解释。
func renderedMCPEndpoint(policy mcpendpoint.Policy, capability automation.EnvironmentCapability, rendered json.RawMessage) (automation.MCPEndpoint, bool) {
	var content struct {
		MCPServers map[string]struct {
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if json.Unmarshal(rendered, &content) != nil || len(content.MCPServers) != 1 {
		return automation.MCPEndpoint{}, false
	}
	name := strings.TrimSpace(capability.Name)
	if name == "" {
		return automation.MCPEndpoint{}, false
	}
	for _, server := range content.MCPServers {
		parsed, err := policy.Check(strings.TrimSpace(server.URL))
		if err != nil {
			return automation.MCPEndpoint{}, false
		}
		endpoint := automation.MCPEndpoint{Ref: capability.Ref, Name: name, URL: parsed.String()}
		names := make([]string, 0, len(server.Headers))
		for header := range server.Headers {
			names = append(names, header)
		}
		sort.Strings(names)
		for _, header := range names {
			value := server.Headers[header]
			if strings.TrimSpace(header) == "" || strings.ContainsAny(header+value, "\r\n\x00") {
				return automation.MCPEndpoint{}, false
			}
			endpoint.Headers = append(endpoint.Headers, automation.HTTPHeader{Name: header, Value: value})
		}
		return endpoint, true
	}
	return automation.MCPEndpoint{}, false
}
