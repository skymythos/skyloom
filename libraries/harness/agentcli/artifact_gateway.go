package agentcli

import (
	"errors"
	"net/url"
	"regexp"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpstdio"
)

var gatewayMCPPath = regexp.MustCompile(`^/mcp/[a-f0-9]{64}$`)

// 只有控制面已验证并交换的 Gateway 配置可使用集群 HTTP；普通资产保持 HTTPS 合同。
// Sandbox 无控制面管理 Token，通过受信 lease 的标记和严格地址形状收窄这个例外。
func validArtifactMCPURL(value string, trustedGateway bool) bool {
	parsed, err := url.ParseRequestURI(value)
	if err != nil || !safeArtifactMCPURL(parsed) {
		return false
	}
	if !trustedGateway {
		return parsed.Scheme == "https"
	}
	return validGatewayArtifactURL(parsed)
}
func safeArtifactMCPURL(parsed *url.URL) bool {
	return parsed.Host != "" && parsed.User == nil && parsed.RawQuery == "" && parsed.Fragment == ""
}
func validGatewayArtifactURL(parsed *url.URL) bool {
	if parsed.RawPath != "" || parsed.ForceQuery || !gatewayMCPPath.MatchString(parsed.Path) {
		return false
	}
	if parsed.Scheme == "https" {
		return true
	}
	return parsed.Scheme == "http" && internalGatewayHostname(parsed.Hostname())
}

func internalGatewayHostname(host string) bool {
	normalized := strings.ToLower(host)
	switch normalized {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return strings.HasSuffix(normalized, ".svc") || strings.HasSuffix(normalized, ".svc.cluster.local")
}

func validateArtifactMCPServer(name string, server mcpServer, trustedGateway bool) error {
	if !validArtifactMCPServerShape(name, server) {
		return errors.New("invalid MCP server")
	}
	if server.URL != "" && !validArtifactMCPURL(server.URL, trustedGateway) {
		return errors.New("invalid MCP server URL")
	}
	if server.Command != "" {
		if trustedGateway {
			return errors.New("gateway MCP cannot contain a command")
		}
		if err := mcpstdio.Validate(mcpstdio.Server{Command: server.Command, Args: server.Args, Env: server.Env}); err != nil {
			return err
		}
	}
	return validateArtifactMCPValues(server)
}

func validArtifactMCPServerShape(name string, server mcpServer) bool {
	return runtimeNamePattern.MatchString(name) && (server.Command == "") != (server.URL == "") && len(server.Args) <= 32 && len(server.Env) <= 32 && len(server.Headers) <= 32
}

func validateArtifactMCPValues(server mcpServer) error {
	for key, value := range server.Env {
		if !envPattern.MatchString(key) || strings.ContainsAny(value, "\x00\r\n") {
			return errors.New("invalid MCP server environment")
		}
	}
	for key, value := range server.Headers {
		if strings.TrimSpace(key) == "" || strings.ContainsAny(key+value, "\x00\r\n") {
			return errors.New("invalid MCP server header")
		}
	}
	return nil
}
