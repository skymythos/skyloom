package integrations

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/textproto"
	"sort"
	"strings"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpstdio"
)

// MCPAssetPolicyReader 提供资产级 MCP 工具执行策略查询接口。
type MCPAssetPolicyReader interface {
	EffectiveMCPAssetPolicy(ctx context.Context, assetID string) (assetlibrary.MCPAssetPolicy, error)
}

// ApplyMarketplaceMCPPolicyHints 将 Marketplace 资产的 allow/ask 提示映射至会话级 MCPServer。
func ApplyMarketplaceMCPPolicyHints(ctx context.Context, assets MCPAssetPolicyReader, assetID string, server *native.MCPServer) {
	if assets == nil || server == nil || strings.TrimSpace(assetID) == "" {
		return
	}
	pol, err := assets.EffectiveMCPAssetPolicy(ctx, assetID)
	if err != nil {
		return
	}
	server.DefaultToolPolicy, server.ToolPolicies = assetlibrary.ProjectMCPToolHints(pol)
}

type selectedMCPConfig struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
}

// SelectedMCPServer 将解析后的制品配置投影为会话层 MCPServer 描述。
func SelectedMCPServer(configuration artifactruntime.Configuration) (native.MCPServer, error) {
	var content struct {
		MCPServers map[string]selectedMCPConfig `json:"mcpServers"`
	}
	if json.Unmarshal(configuration.Content, &content) != nil || len(content.MCPServers) != 1 {
		return native.MCPServer{}, workspaceagent.ErrCapabilityUnavailable
	}
	for name, value := range content.MCPServers {
		return buildSelectedMCPServer(configuration, name, value)
	}
	return native.MCPServer{}, workspaceagent.ErrCapabilityUnavailable
}

func buildSelectedMCPServer(configuration artifactruntime.Configuration, name string, value selectedMCPConfig) (native.MCPServer, error) {
	if name == "" || (value.URL == "" && value.Command == "") || len(value.Headers) > 32 {
		return native.MCPServer{}, workspaceagent.ErrCapabilityUnavailable
	}
	sum := sha256.Sum256([]byte(configuration.Binding.ID + "\x00" + name))
	server := native.MCPServer{
		Name: "selected-" + hex.EncodeToString(sum[:8]), URL: value.URL,
		CapabilityID: configuration.Binding.ID, ReleaseVersion: configuration.Binding.Version, CapabilityName: name,
	}
	if value.Command != "" {
		if err := applySelectedStdioConfig(&server, configuration.MCPGateway, value); err != nil {
			return native.MCPServer{}, err
		}
	}
	headers, err := SelectedMCPHeaders(value.Headers)
	if err != nil {
		return native.MCPServer{}, err
	}
	server.Headers = headers
	return server, nil
}

func applySelectedStdioConfig(server *native.MCPServer, mcpGateway bool, value selectedMCPConfig) error {
	if mcpGateway || value.URL != "" || len(value.Headers) > 0 {
		return workspaceagent.ErrCapabilityUnavailable
	}
	if err := mcpstdio.Validate(mcpstdio.Server{Command: value.Command, Args: value.Args, Env: value.Env}); err != nil {
		return workspaceagent.ErrCapabilityUnavailable
	}
	server.Type, server.Command, server.Args, server.Env = "stdio", value.Command, value.Args, value.Env
	return nil
}

// ValidSelectedMCP 校验选定 MCP 制品集合的格式约束。
func ValidSelectedMCP(selection *artifactruntime.Selection) bool {
	if selection.EnvironmentID == "" || len(selection.Artifacts) > 32 {
		return false
	}
	for _, binding := range selection.Artifacts {
		if binding.Kind != "mcp" || binding.ID == "" || binding.Version == "" || binding.TemplateVersion != binding.Version {
			return false
		}
	}
	return true
}

// SelectedMCPHeaders 规范化并校验 MCP HTTP 请求头映射。
func SelectedMCPHeaders(values map[string]string) ([]native.HTTPHeader, error) {
	names := make([]string, 0, len(values))
	for key := range values {
		names = append(names, key)
	}
	sort.Strings(names)
	headers := make([]native.HTTPHeader, 0, len(names))
	seen := map[string]bool{}
	for _, key := range names {
		canonical := textproto.CanonicalMIMEHeaderKey(key)
		if canonical == "" || strings.ContainsAny(key+values[key], "\r\n") || seen[canonical] {
			return nil, workspaceagent.ErrCapabilityUnavailable
		}
		seen[canonical] = true
		headers = append(headers, native.HTTPHeader{Name: canonical, Value: values[key]})
	}
	return headers, nil
}

func AutoLarkSelectionForChannel(ctx context.Context, resolver interface {
	ResolveSelectedMCP(context.Context, iam.Principal, string, string, *artifactruntime.Selection) ([]native.MCPServer, error)
}, principal iam.Principal, workspaceID, provider string, existing *artifactruntime.Selection) *artifactruntime.Selection {
	target := autoEnterpriseMCPTarget(provider)
	if existing != nil || target == "" {
		return existing
	}
	sel := &artifactruntime.Selection{EnvironmentID: "default", Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: OfficialMCPID(target), Version: "1.0.0", TemplateVersion: "1.0.0"}}}
	if resolved, err := resolver.ResolveSelectedMCP(ctx, principal, workspaceID, "im-preflight", sel); err == nil && len(resolved) > 0 {
		return sel
	}
	return existing
}

func autoEnterpriseMCPTarget(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "lark", "feishu":
		return "lark"
	case "slack":
		return "slack"
	case "dingtalk":
		return "dingtalk"
	case "wecom":
		return "wecom"
	default:
		return ""
	}
}

func AutoLarkSelectionForPlatformTurn(ctx context.Context, resolver interface {
	ResolveSelectedMCP(context.Context, iam.Principal, string, string, *artifactruntime.Selection) ([]native.MCPServer, error)
}, principal iam.Principal, workspaceID, sessionProvider, eventProvider, configProvider string, group bool, existing *artifactruntime.Selection) *artifactruntime.Selection {
	if group || existing != nil || resolver == nil || strings.TrimSpace(workspaceID) == "" {
		return existing
	}
	return AutoLarkSelectionForChannel(ctx, resolver, principal, workspaceID, firstPlatformLarkProvider(sessionProvider, eventProvider, configProvider), existing)
}

func firstPlatformLarkProvider(sessionProvider, eventProvider, configProvider string) string {
	for _, v := range []string{sessionProvider, eventProvider, configProvider} {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return "lark"
}

type InstallationRuntimeResolver interface {
	ResolveRuntime(context.Context, iam.Principal, string, string, *artifactruntime.Selection) (artifactruntime.Payload, error)
}

func CloudTurnMCPServerSpecs(ctx context.Context, resolver InstallationRuntimeResolver, principal iam.Principal, workspaceID, useID string, selection *artifactruntime.Selection, fromIM bool) []managed.MCPServerSpec {
	if resolver == nil || principal.SubjectID == "" || strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(useID) == "" {
		return nil
	}
	configs := resolveCloudTurnMCPConfigs(ctx, resolver, principal, workspaceID, useID, selection, fromIM)
	if len(configs) == 0 {
		return nil
	}
	specs := make([]managed.MCPServerSpec, 0, len(configs))
	for _, cfg := range configs {
		srv, err := SelectedMCPServer(cfg)
		if err != nil {
			continue
		}
		specs = append(specs, managed.MCPServerSpec{
			Name: srv.Name, Type: srv.Type, URL: srv.URL, Command: srv.Command, Args: srv.Args,
			Headers: headerSliceToMap(srv.Headers),
		})
	}
	return specs
}

func resolveCloudTurnMCPConfigs(ctx context.Context, resolver InstallationRuntimeResolver, principal iam.Principal, workspaceID, useID string, selection *artifactruntime.Selection, fromIM bool) []artifactruntime.Configuration {
	var configs []artifactruntime.Configuration
	if selection != nil && ValidSelectedMCP(selection) && len(selection.Artifacts) > 0 {
		if payload, err := resolver.ResolveRuntime(ctx, principal, workspaceID, useID, selection); err == nil {
			configs = append(configs, payload.Configurations...)
		}
	}
	larkID := OfficialMCPID("lark")
	if fromIM && !selectionHasArtifact(selection, larkID) {
		autoSel := &artifactruntime.Selection{
			EnvironmentID: defaultSelectionEnv(selection),
			Artifacts:     []artifactruntime.Binding{{Kind: "mcp", ID: larkID, Version: "1.0.0", TemplateVersion: "1.0.0"}},
		}
		if payload, err := resolver.ResolveRuntime(ctx, principal, workspaceID, useID+":im-lark", autoSel); err == nil {
			configs = append(configs, payload.Configurations...)
		}
	}
	return configs
}

func selectionHasArtifact(sel *artifactruntime.Selection, id string) bool {
	if sel == nil {
		return false
	}
	for _, b := range sel.Artifacts {
		if b.ID == id {
			return true
		}
	}
	return false
}

func defaultSelectionEnv(sel *artifactruntime.Selection) string {
	if sel != nil && strings.TrimSpace(sel.EnvironmentID) != "" {
		return strings.TrimSpace(sel.EnvironmentID)
	}
	return "default"
}

func headerSliceToMap(headers []native.HTTPHeader) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	out := make(map[string]string, len(headers))
	for _, h := range headers {
		if h.Name != "" && h.Value != "" {
			out[h.Name] = h.Value
		}
	}
	return out
}
