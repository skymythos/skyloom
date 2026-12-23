package stageregistry

import (
	"strings"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
)

func validAgentSource(spec Spec) bool {
	if spec.Employee == nil {
		return strings.TrimSpace(spec.Model) != "" && strings.TrimSpace(spec.Prompt) != ""
	}
	if spec.AllowSubagents || len(spec.Subagents) != 0 {
		return false
	}
	return flowspec.ValidEmployeeSource(flowspec.WorkNode{
		Employee: spec.Employee, Prompt: spec.Prompt, Model: spec.Model,
		AgentRuntime: spec.AgentRuntime, Skills: spec.Skills, MCP: spec.MCP, MCPAllowedTools: spec.MCPAllowedTools,
		Hooks: spec.Hooks, Interaction: spec.Interaction, AttemptBudget: spec.AttemptBudget, Environment: spec.Environment, Caches: spec.Caches,
	})
}
