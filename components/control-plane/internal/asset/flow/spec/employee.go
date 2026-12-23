package flowspec

import (
	"strings"

	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

type EmployeeReference struct {
	ID string `json:"id"`
}

func CloneEmployee(ref *EmployeeReference) *EmployeeReference {
	if ref == nil {
		return nil
	}
	copy := *ref
	return &copy
}

func ValidEmployeeSource(node WorkNode) bool {
	if node.Employee == nil {
		return true
	}
	if node.Employee.ID == "" || strings.TrimSpace(node.Employee.ID) != node.Employee.ID {
		return false
	}
	return node.Prompt == "" && node.Model == "" && node.AgentRuntime == (executionmanifest.AgentRuntime{}) &&
		employeeExecutionOptionsEmpty(node)
}

func employeeExecutionOptionsEmpty(node WorkNode) bool {
	return len(node.Skills)+len(node.MCP)+len(node.MCPAllowedTools)+len(node.EmployeeMCPToolPolicies)+len(node.Subagents)+len(node.Hooks)+len(node.Environment)+len(node.Caches) == 0 &&
		node.Interaction == (executionmanifest.Interaction{}) && node.AttemptBudget.MaxTurns == 0 && node.AttemptBudget.MaxTokens == 0 && node.AttemptBudget.MaxCost == nil
}
