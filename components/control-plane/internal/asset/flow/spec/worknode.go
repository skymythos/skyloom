// Package flowspec 定义 Flow 资产与任务规划共用的节点结构及稳定 JSON 表示。
// 它不依赖 Planner Application，不拥有候选、任务快照或定稿状态。
package flowspec

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type WorkNodeKind string

const (
	WorkNodeTemplate  WorkNodeKind = "template"
	WorkNodeGenerated WorkNodeKind = "generated"
)

type WorkNodeReference struct {
	WorkspaceID string `json:"workspaceId,omitempty"`
	Name        string `json:"name"`
	Version     string `json:"version,omitempty"`
	Digest      string `json:"digest,omitempty"`
}

// ArtifactContract attaches an immutable, machine-checkable contract to one
// legacy string output. Outputs deliberately remain strings so existing Flow
// releases stay wire-compatible.
type ArtifactContract struct {
	MediaType    string `json:"mediaType,omitempty"`
	SchemaRef    string `json:"schemaRef,omitempty"`
	SchemaDigest string `json:"schemaDigest,omitempty"`
	GateKind     string `json:"gateKind,omitempty"`
	Required     bool   `json:"required"`
}

type CompletionApproval struct {
	Artifact         string `json:"artifact"`
	Timeout          string `json:"timeout"`
	OnTimeout        string `json:"onTimeout"`
	EnabledWhenInput string `json:"enabledWhenInput,omitempty"`
}

type WorkNode struct {
	EmployeeID         string                                  `json:"employeeId,omitempty"`
	ID                 string                                  `json:"id"`
	Title              string                                  `json:"title"`
	Kind               WorkNodeKind                            `json:"kind"`
	Employee           *EmployeeReference                      `json:"employee,omitempty"`
	Template           *WorkNodeReference                      `json:"template,omitempty"`
	Prompt             string                                  `json:"prompt,omitempty"`
	Model              string                                  `json:"model"`
	DependsOn          []string                                `json:"dependsOn,omitempty"`
	Inputs             []string                                `json:"inputs,omitempty"`
	Outputs            []string                                `json:"outputs"`
	OutputContracts    map[string]ArtifactContract             `json:"outputContracts,omitempty"`
	CompletionApproval *CompletionApproval                     `json:"completionApproval,omitempty"`
	PromoteChanges     bool                                    `json:"promoteChanges,omitempty"`
	Skills             []string                                `json:"skills,omitempty"`
	MCP                []string                                `json:"mcp,omitempty"`
	MCPAllowedTools    map[string][]string                     `json:"mcpAllowedTools,omitempty"`
	AgentRuntime       executionmanifest.AgentRuntime          `json:"agentRuntime,omitempty"`
	Hooks              []executionmanifest.RuntimeHook         `json:"hooks,omitempty"`
	Subagents          []executionmanifest.Subagent            `json:"subagents,omitempty"`
	AttemptBudget      executionmanifest.AttemptBudget         `json:"attemptBudget,omitempty"`
	Interaction        executionmanifest.Interaction           `json:"interaction,omitempty"`
	Environment        []executionmanifest.EnvironmentVariable `json:"environment,omitempty"`
	Caches             []executionmanifest.VersionReference    `json:"caches,omitempty"`

	EmployeeMCPToolPolicies map[string]map[string]string `json:"employeeMcpToolPolicies,omitempty"`
}

// Flow definitions keep agentRuntime as the stable runtime ID used by the
// Console and persisted registries. Internally, planning carries the
// structured Manifest value so Task preflight can freeze the exact adapter.
func (s WorkNode) MarshalJSON() ([]byte, error) {
	type wire struct {
		EmployeeID         string                                  `json:"employeeId,omitempty"`
		ID                 string                                  `json:"id"`
		Title              string                                  `json:"title"`
		Kind               WorkNodeKind                            `json:"kind"`
		Employee           *EmployeeReference                      `json:"employee,omitempty"`
		Template           *WorkNodeReference                      `json:"template,omitempty"`
		Prompt             string                                  `json:"prompt,omitempty"`
		Model              string                                  `json:"model"`
		AgentRuntime       string                                  `json:"agentRuntime,omitempty"`
		DependsOn          []string                                `json:"dependsOn,omitempty"`
		Inputs             []string                                `json:"inputs,omitempty"`
		Outputs            []string                                `json:"outputs"`
		OutputContracts    map[string]ArtifactContract             `json:"outputContracts,omitempty"`
		CompletionApproval *CompletionApproval                     `json:"completionApproval,omitempty"`
		PromoteChanges     bool                                    `json:"promoteChanges,omitempty"`
		Skills             []string                                `json:"skills,omitempty"`
		MCP                []string                                `json:"mcp,omitempty"`
		MCPAllowedTools    map[string][]string                     `json:"mcpAllowedTools,omitempty"`
		Hooks              []executionmanifest.RuntimeHook         `json:"hooks,omitempty"`
		Subagents          []executionmanifest.Subagent            `json:"subagents,omitempty"`
		AttemptBudget      *executionmanifest.AttemptBudget        `json:"attemptBudget,omitempty"`
		Interaction        *executionmanifest.Interaction          `json:"interaction,omitempty"`
		Environment        []executionmanifest.EnvironmentVariable `json:"environment,omitempty"`
		Caches             []executionmanifest.VersionReference    `json:"caches,omitempty"`

		EmployeeMCPToolPolicies map[string]map[string]string `json:"employeeMcpToolPolicies,omitempty"`
	}
	var attemptBudget *executionmanifest.AttemptBudget
	if s.AttemptBudget != (executionmanifest.AttemptBudget{}) {
		attemptBudget = &s.AttemptBudget
	}
	var interaction *executionmanifest.Interaction
	if s.Interaction != (executionmanifest.Interaction{}) {
		interaction = &s.Interaction
	}
	return json.Marshal(wire{EmployeeID: s.EmployeeID, ID: s.ID, Title: s.Title, Kind: s.Kind, Employee: s.Employee, Template: s.Template, Prompt: s.Prompt, Model: s.Model, AgentRuntime: s.AgentRuntime.Name, DependsOn: s.DependsOn, Inputs: s.Inputs, Outputs: s.Outputs, OutputContracts: s.OutputContracts, CompletionApproval: s.CompletionApproval, PromoteChanges: s.PromoteChanges, Skills: s.Skills, MCP: s.MCP, MCPAllowedTools: s.MCPAllowedTools, EmployeeMCPToolPolicies: s.EmployeeMCPToolPolicies, Hooks: s.Hooks, Subagents: s.Subagents, AttemptBudget: attemptBudget, Interaction: interaction, Environment: s.Environment, Caches: s.Caches})
}

func (s *WorkNode) UnmarshalJSON(content []byte) error {
	type wire struct {
		EmployeeID         string                                  `json:"employeeId,omitempty"`
		ID                 string                                  `json:"id"`
		Title              string                                  `json:"title"`
		Kind               WorkNodeKind                            `json:"kind"`
		Employee           *EmployeeReference                      `json:"employee,omitempty"`
		Template           *WorkNodeReference                      `json:"template,omitempty"`
		Prompt             string                                  `json:"prompt,omitempty"`
		Model              string                                  `json:"model"`
		DependsOn          []string                                `json:"dependsOn,omitempty"`
		Inputs             []string                                `json:"inputs,omitempty"`
		Outputs            []string                                `json:"outputs"`
		OutputContracts    map[string]ArtifactContract             `json:"outputContracts,omitempty"`
		CompletionApproval *CompletionApproval                     `json:"completionApproval,omitempty"`
		PromoteChanges     bool                                    `json:"promoteChanges,omitempty"`
		Skills             []string                                `json:"skills,omitempty"`
		MCP                []string                                `json:"mcp,omitempty"`
		MCPAllowedTools    map[string][]string                     `json:"mcpAllowedTools,omitempty"`
		AgentRuntime       json.RawMessage                         `json:"agentRuntime,omitempty"`
		Hooks              []executionmanifest.RuntimeHook         `json:"hooks,omitempty"`
		Subagents          []executionmanifest.Subagent            `json:"subagents,omitempty"`
		AttemptBudget      executionmanifest.AttemptBudget         `json:"attemptBudget,omitempty"`
		Interaction        executionmanifest.Interaction           `json:"interaction,omitempty"`
		Environment        []executionmanifest.EnvironmentVariable `json:"environment,omitempty"`
		Caches             []executionmanifest.VersionReference    `json:"caches,omitempty"`

		EmployeeMCPToolPolicies map[string]map[string]string `json:"employeeMcpToolPolicies,omitempty"`
	}
	var value wire
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	runtime := executionmanifest.AgentRuntime{}
	if len(value.AgentRuntime) != 0 && string(value.AgentRuntime) != "null" {
		if value.AgentRuntime[0] == '"' {
			if err := json.Unmarshal(value.AgentRuntime, &runtime.Name); err != nil {
				return err
			}
		} else if err := json.Unmarshal(value.AgentRuntime, &runtime); err != nil {
			return err
		}
	}
	*s = WorkNode{EmployeeID: value.EmployeeID, ID: value.ID, Title: value.Title, Kind: value.Kind, Employee: value.Employee, Template: value.Template, Prompt: value.Prompt, Model: value.Model, DependsOn: value.DependsOn, Inputs: value.Inputs, Outputs: value.Outputs, OutputContracts: value.OutputContracts, CompletionApproval: value.CompletionApproval, PromoteChanges: value.PromoteChanges, Skills: value.Skills, MCP: value.MCP, MCPAllowedTools: CloneMCPAllowedTools(value.MCPAllowedTools), EmployeeMCPToolPolicies: value.EmployeeMCPToolPolicies, AgentRuntime: runtime, Hooks: value.Hooks, Subagents: value.Subagents, AttemptBudget: value.AttemptBudget, Interaction: value.Interaction, Environment: value.Environment, Caches: value.Caches}
	return nil
}

// CloneMCPAllowedTools 深拷贝 WorkNode/Flow 级 MCP 工具白名单，保留非 nil 空切片 [] 以区分“全禁用”与“未限制”。
func CloneMCPAllowedTools(allowed map[string][]string) map[string][]string {
	if len(allowed) == 0 {
		return nil
	}
	out := make(map[string][]string, len(allowed))
	for ref, tools := range allowed {
		if tools == nil {
			continue
		}
		cloned := make([]string, len(tools))
		copy(cloned, tools)
		out[ref] = cloned
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ValidateMCPAllowedTools 校验 WorkNode 配置的 MCP 工具白名单：key 必须已在 mcp 列表中，工具列表非 nil 且合法。
func ValidateMCPAllowedTools(mcp []string, allowed map[string][]string) error {
	if len(allowed) == 0 {
		return nil
	}
	for ref, tools := range allowed {
		if !slices.Contains(mcp, ref) {
			return fmt.Errorf("mcpAllowedTools key %q must be declared in mcp list", ref)
		}
		if tools == nil {
			return fmt.Errorf("mcpAllowedTools[%q] must not be null", ref)
		}
		if err := artifactruntime.ValidateAllowedTools(tools); err != nil {
			return fmt.Errorf("mcpAllowedTools[%q]: %w", ref, err)
		}
	}
	return nil
}
