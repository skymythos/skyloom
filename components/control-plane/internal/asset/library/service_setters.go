package assetlibrary

import "github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"

// mcpPolicy 是发布 MCP 时使用的地址策略。
type mcpPolicy = mcpendpoint.Policy

// defaultMCPPolicy 是平台默认值：允许 HTTP 和内网地址。
var defaultMCPPolicy = mcpPolicy{AllowPlaintext: true}

func (s *Service) SetAgentCapabilityValidator(validator AgentCapabilityValidator) error {
	if s == nil || validator == nil {
		return ErrInvalid
	}
	s.agentCapabilities = validator
	return nil
}

func (s *Service) SetAgentModelRecommendationValidator(validator AgentModelRecommendationValidator) error {
	if s == nil || validator == nil {
		return ErrInvalid
	}
	s.agentModels = validator
	return nil
}

// UseMCPPolicy 设置发布 MCP 时使用的地址策略，由进程启动时从环境读取一次。
// 名字不以 Set 开头：它不返回错误，装配根的端口安装检查只针对返回错误的 Set 方法。
func (s *Service) UseMCPPolicy(policy mcpendpoint.Policy) {
	s.mcpPolicy = policy
}
