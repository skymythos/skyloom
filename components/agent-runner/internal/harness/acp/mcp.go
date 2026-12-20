package acpharness

import (
	"errors"
	"net/textproto"
	"net/url"
	"regexp"
	"sort"
	"strings"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpstdio"
	acp "github.com/coder/acp-go-sdk"
)

// NativeMCPServers 转换已授权的 MCP 声明，保留传输、重复名称和只读声明校验。
func NativeMCPServers(values []native.MCPServer) ([]acp.McpServer, error) {
	result := make([]acp.McpServer, 0, len(values))
	seen := map[string]struct{}{}
	for _, value := range values {
		server, err := nativeMCPServer(value, seen)
		if err != nil {
			return nil, err
		}
		seen[value.Name] = struct{}{}
		result = append(result, server)
	}
	return result, nil
}

func nativeMCPServer(value native.MCPServer, seen map[string]struct{}) (acp.McpServer, error) {
	if value.Type != "stdio" {
		return httpMCPServer(value, seen)
	}
	server, err := StdioMCPServer(value)
	if err != nil || hasMCPName(seen, value.Name) {
		return acp.McpServer{}, errors.New("invalid or duplicate stdio MCP server")
	}
	if len(value.ReadOnlyTools) > 0 {
		return acp.McpServer{}, errors.New("stdio MCP cannot declare platform query tools")
	}
	return server, nil
}

func httpMCPServer(value native.MCPServer, seen map[string]struct{}) (acp.McpServer, error) {
	if !httpTransport(value) {
		return acp.McpServer{}, errors.New("invalid MCP server transport")
	}
	parsed, err := url.Parse(value.URL)
	if err != nil || parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.Host == "" || !validID(value.Name) {
		return acp.McpServer{}, errors.New("invalid MCP server")
	}
	if hasMCPName(seen, value.Name) {
		return acp.McpServer{}, errors.New("duplicate MCP server")
	}
	headers, err := mcpHeaders(value.Headers)
	if err != nil {
		return acp.McpServer{}, err
	}
	meta, err := TrustedReadOnlyMCPMetadata(value)
	if err != nil {
		return acp.McpServer{}, err
	}
	return acp.McpServer{Http: &acp.McpServerHttpInline{Meta: meta, Name: value.Name, Type: "http", Url: value.URL, Headers: headers}}, nil
}

func httpTransport(value native.MCPServer) bool {
	return value.Command == "" && len(value.Args) == 0 && len(value.Env) == 0 && (value.Type == "" || value.Type == "http")
}

func mcpHeaders(values []native.HTTPHeader) ([]acp.HttpHeader, error) {
	headers := make([]acp.HttpHeader, 0, len(values))
	seen := map[string]bool{}
	for _, header := range values {
		name := textproto.CanonicalMIMEHeaderKey(strings.TrimSpace(header.Name))
		if name == "" || strings.ContainsAny(name, "\r\n") || strings.ContainsAny(header.Value, "\r\n") {
			return nil, errors.New("invalid MCP header")
		}
		if seen[name] {
			return nil, errors.New("duplicate MCP header")
		}
		seen[name] = true
		headers = append(headers, acp.HttpHeader{Name: name, Value: header.Value})
	}
	return headers, nil
}

var mcpName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,200}$`)

func validID(value string) bool { return mcpName.MatchString(value) }

func hasMCPName(seen map[string]struct{}, name string) bool { _, exists := seen[name]; return exists }

func StdioMCPServer(value native.MCPServer) (acp.McpServer, error) {
	if !validID(value.Name) || value.URL != "" || len(value.Headers) > 0 {
		return acp.McpServer{}, errors.New("invalid stdio MCP server")
	}
	if err := mcpstdio.Validate(mcpstdio.Server{Command: value.Command, Args: value.Args, Env: value.Env}); err != nil {
		return acp.McpServer{}, err
	}
	env := make([]acp.EnvVariable, 0, len(value.Env))
	for key, item := range value.Env {
		env = append(env, acp.EnvVariable{Name: key, Value: item})
	}
	sort.Slice(env, func(i, j int) bool { return env[i].Name < env[j].Name })
	// ACP Args 是必填数组；零参数也必须编码为 []，不能发送 null。
	return acp.McpServer{Stdio: &acp.McpServerStdio{Name: value.Name, Command: value.Command, Args: append([]string{}, value.Args...), Env: env}}, nil
}

// 查询清单来自平台注册定义，不从远端 MCP annotations 或工具输出推断。
func TrustedReadOnlyMCPMetadata(server native.MCPServer) (map[string]any, error) {
	if len(server.ReadOnlyTools) == 0 {
		return nil, nil
	}
	if server.CapabilityID != "" || len(server.ReadOnlyTools) > 256 {
		return nil, errors.New("invalid platform MCP query declaration")
	}
	if server.Name != "skymythos-platform" && server.Name != native.SessionToolsServerName && server.Name != "skymythos-project" {
		return nil, errors.New("invalid platform MCP query declaration")
	}
	names := make([]string, 0, len(server.ReadOnlyTools))
	seen := map[string]bool{}
	for _, name := range server.ReadOnlyTools {
		if !validID(name) || seen[name] {
			return nil, errors.New("invalid or duplicate platform MCP query")
		}
		if server.Name == native.SessionToolsServerName && name != native.SessionToolSkillRead && name != native.SessionToolPresentUI {
			return nil, errors.New("invalid session MCP query declaration")
		}
		if server.Name == "skymythos-project" && name != native.SessionToolProjectMemoryRecall && name != native.SessionToolProjectThreadGet && name != native.SessionToolProjectThreadDeliveryGet && name != native.SessionToolProjectThreadDispatchGet {
			return nil, errors.New("invalid project MCP query declaration")
		}
		seen[name] = true
		names = append(names, name)
	}
	return map[string]any{"fusion.io/readOnlyTools": names}, nil
}
