package mcpgateway

import (
	"encoding/json"
	"errors"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

// Definition 表达发布源；服务名保持用户发布时的单个 mcpServers 键。
type Definition struct {
	Description string                `json:"description,omitempty"`
	Servers     map[string]api.Source `json:"mcpServers"`
}

// ParseSource 将旧 {url,headers} 与新版源统一；不承担发布与地址策略校验。
func ParseSource(raw json.RawMessage) (string, api.Source, error) {
	var value Definition
	if json.Unmarshal(raw, &value) != nil || len(value.Servers) != 1 {
		return "", api.Source{}, errors.New("invalid MCP source")
	}
	for name, source := range value.Servers {
		if source.Type == "" {
			source.Type = "remote_mcp"
		}
		if source.Auth.Type == "" {
			source.Auth.Type = "none"
			if len(source.Headers) > 0 {
				source.Auth.Type = "header"
			}
		}
		return name, source, nil
	}
	return "", api.Source{}, errors.New("invalid MCP source")
}

// RequiresGateway 只允许未声明新协议的旧远端定义保留直连兼容。
func RequiresGateway(raw json.RawMessage) bool {
	var value Definition
	if json.Unmarshal(raw, &value) != nil || len(value.Servers) != 1 {
		return true
	}
	for _, source := range value.Servers {
		return sourceRequiresGateway(source)
	}
	return true
}

func sourceRequiresGateway(source api.Source) bool {
	if source.Transport != "" || source.Type != "" || source.Document != "" || source.DocumentURL != "" {
		return true
	}
	return source.Auth.Type == "oauth" || source.Auth.Type == "query" || len(source.Query) != 0 || source.AllowedTools != nil
}

// RuntimeContent 删除上游定义，只保留 Gateway 的标准 MCP URL 和绑定凭据。
func RuntimeContent(name string, prepared api.Prepared) (json.RawMessage, error) {
	return json.Marshal(map[string]any{"mcpServers": map[string]any{name: map[string]any{"url": prepared.URL, "headers": prepared.Headers}}})
}
