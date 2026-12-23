package workspaceagent

import (
	"encoding/json"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

func sandboxDiagnosticQueryDefinition(query QueryToolDefinition) (agentruntime.RuntimeToolDefinition, string, bool) {
	if query.Version != "v1" {
		return agentruntime.RuntimeToolDefinition{}, "", false
	}
	definition := agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolQuery, Name: query.Name, Version: query.Version, Description: query.Description, InputSchema: query.InputSchema, OutputSchema: query.OutputSchema, Timeout: query.Timeout, MaxOutputBytes: query.MaxOutputBytes}
	switch query.Name {
	case AssistantPageResourceToolName:
		definition.Description = "Inspect the fixed task using its existing safe projection (at most three WorkNodes and three attempts each). This is a bounded view, not complete pagination. No other resource may be selected."
		definition.InputSchema = json.RawMessage(`{"type":"object","properties":{"taskId":{"type":"string","minLength":1,"maxLength":256}},"additionalProperties":false}`)
		return definition, "inspectTask", true
	case AssistantTaskLogsToolName:
		definition.InputSchema = json.RawMessage(`{"type":"object","required":["source"],"properties":{"taskId":{"type":"string","minLength":1,"maxLength":256},"workNodeId":{"type":"string","minLength":1,"maxLength":256},"source":{"type":"string","enum":["attempt_error","claude_debug","codex_log"]},"attempt":{"type":"integer","minimum":0},"generation":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":1,"maximum":16384}},"additionalProperties":false}`)
		return definition, "taskLogs", true
	default:
		return agentruntime.RuntimeToolDefinition{}, "", false
	}
}

func sandboxDiagnosticQueryArguments(query AuthorizedQueryTool, target sandboxdiagnostic.Target, raw json.RawMessage) (json.RawMessage, error) {
	var arguments map[string]any
	if json.Unmarshal(raw, &arguments) != nil || arguments == nil || arguments["workspaceId"] != target.WorkspaceID {
		return nil, ErrInvalidQueryTool
	}
	delete(arguments, "workspaceId")
	var translated map[string]any
	if query.Definition().Name == AssistantPageResourceToolName {
		if supplied, ok := arguments["taskId"]; ok && supplied != target.ID {
			return nil, ErrForbidden
		}
		translated = map[string]any{"kind": "task", "id": target.ID}
	} else {
		var err error
		translated, err = bindSandboxDiagnosticLogArguments(target, arguments)
		if err != nil {
			return nil, err
		}
	}
	// AuthorizedQueryTool 本身仅核对 Workspace；须在注入之前执行完整 Schema 校验。
	if !query.ValidateArguments(translated) {
		return nil, ErrInvalidQueryTool
	}
	translated["workspaceId"] = target.WorkspaceID
	return json.Marshal(translated)
}

func bindSandboxDiagnosticLogArguments(target sandboxdiagnostic.Target, arguments map[string]any) (map[string]any, error) {
	bindings := map[string]any{"taskId": target.ID, "generation": float64(target.ExecutionGeneration)}
	if target.WorkNodeID != "" {
		bindings["workNodeId"] = target.WorkNodeID
	}
	if target.Attempt != 0 {
		bindings["attempt"] = float64(target.Attempt)
	}
	for name, fixed := range bindings {
		if supplied, exists := arguments[name]; exists && supplied != fixed {
			return nil, ErrForbidden
		}
		arguments[name] = fixed
	}
	return arguments, nil
}

func sandboxDiagnosticQueryOutput(query AuthorizedQueryTool, target sandboxdiagnostic.Target, arguments, output json.RawMessage) (json.RawMessage, error) {
	var value any
	if len(output) > query.Definition().MaxOutputBytes || json.Unmarshal(output, &value) != nil || !query.ValidateOutput(value) {
		return nil, ErrRuntimeFailed
	}
	if query.Definition().Name == AssistantTaskLogsToolName {
		var selected struct {
			WorkNodeID string `json:"workNodeId"`
			Attempt    int    `json:"attempt"`
		}
		if json.Unmarshal(arguments, &selected) != nil {
			return nil, ErrInvalidQueryTool
		}
		target.WorkNodeID, target.Attempt = selected.WorkNodeID, selected.Attempt
		return sandboxDiagnosticLogOutput(target, output)
	}
	return sandboxDiagnosticPageOutput(query, target, output)
}

func sandboxDiagnosticLogOutput(target sandboxdiagnostic.Target, output json.RawMessage) (json.RawMessage, error) {
	var logs AssistantTaskLogsResult
	if json.Unmarshal(output, &logs) != nil || logs.Diagnostic.TaskID != target.ID || logs.Diagnostic.Generation != target.ExecutionGeneration {
		return nil, ErrForbidden
	}
	if target.WorkNodeID != "" && logs.Diagnostic.WorkNodeID != target.WorkNodeID {
		return nil, ErrForbidden
	}
	if target.Attempt != 0 && logs.Diagnostic.Attempt != target.Attempt {
		return nil, ErrForbidden
	}
	return output, nil
}

func sandboxDiagnosticPageOutput(query AuthorizedQueryTool, target sandboxdiagnostic.Target, output json.RawMessage) (json.RawMessage, error) {
	var page AssistantPageResourceDiagnostic
	if json.Unmarshal(output, &page) != nil || page.Kind != "task" || page.ID != target.ID {
		return nil, ErrForbidden
	}
	if page.TaskDiagnosis == nil {
		return output, nil
	}
	page.TaskDiagnosis.WorkNodes = scopeSandboxDiagnosticWorkNodes(page.TaskDiagnosis.WorkNodes, target)
	output, err := json.Marshal(page)
	var value any
	if err != nil || len(output) > query.Definition().MaxOutputBytes || json.Unmarshal(output, &value) != nil || !query.ValidateOutput(value) {
		return nil, ErrRuntimeFailed
	}
	return output, nil
}

func sandboxDiagnosticWorkNodeMatches(node AssistantTaskWorkNode, target sandboxdiagnostic.Target) bool {
	return (target.WorkNodeID == "" || node.ID == target.WorkNodeID) && node.Generation == target.ExecutionGeneration && (target.Attempt == 0 || node.Attempt == target.Attempt)
}

func scopeSandboxDiagnosticWorkNodes(nodes []AssistantTaskWorkNode, target sandboxdiagnostic.Target) []AssistantTaskWorkNode {
	result := make([]AssistantTaskWorkNode, 0, len(nodes))
	for _, node := range nodes {
		if !sandboxDiagnosticWorkNodeMatches(node, target) {
			continue
		}
		attempts := make([]AssistantTaskAttempt, 0, len(node.Attempts))
		for _, attempt := range node.Attempts {
			if attempt.Generation == target.ExecutionGeneration && (target.Attempt == 0 || attempt.Attempt == target.Attempt) {
				attempts = append(attempts, attempt)
			}
		}
		node.Attempts = attempts
		result = append(result, node)
	}
	return result
}
