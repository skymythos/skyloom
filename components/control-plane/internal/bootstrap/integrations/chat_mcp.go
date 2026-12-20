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
	if existing != nil || (!strings.EqualFold(provider, "lark") && !strings.EqualFold(provider, "feishu")) {
		return existing
	}
	sel := &artifactruntime.Selection{EnvironmentID: "default", Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: OfficialMCPID("lark"), Version: "1.0.0", TemplateVersion: "1.0.0"}}}
	if resolved, err := resolver.ResolveSelectedMCP(ctx, principal, workspaceID, "im-preflight", sel); err == nil && len(resolved) > 0 {
		return sel
	}
	return existing
}
