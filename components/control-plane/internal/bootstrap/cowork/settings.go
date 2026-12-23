package cowork

import (
	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

// Settings 是 Cowork 启动时从环境读取一次的配置。
type Settings struct {
	Artifacts agentsservice.Artifacts
	MCPPolicy mcpendpoint.Policy
}

// EnvironmentSettings 读取产物下载和 MCP 地址策略的配置。任何一项无效时返回错误，Cowork 不启动。
func EnvironmentSettings(lookup func(string) (string, bool)) (Settings, error) {
	artifacts, err := Artifacts(lookup)
	if err != nil {
		return Settings{}, err
	}
	policy, err := mcpendpoint.FromEnv(lookup)
	if err != nil {
		return Settings{}, err
	}
	return Settings{Artifacts: artifacts, MCPPolicy: policy}, nil
}
