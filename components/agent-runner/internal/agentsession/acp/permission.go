package acpbot

import (
	"encoding/json"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
)

const (
	maxPermissionInputBytes  = 8192
	maxPermissionReasonRunes = 512
	maxPermissionTargetRunes = 160
)

func (c *Client) buildPermissionRequest(in acp.RequestPermissionRequest) port.Permission {
	var snapshot toolSnapshot
	var secrets []string
	var readOnlyMCP map[string]map[string]bool
	var mcpPolicies map[string]port.MCPServerToolPolicy
	var state *turnState
	if t := c.current(); t != nil {
		state = c.turn(t)
		state.mu.Lock()
		snapshot = state.tools[string(in.ToolCall.ToolCallId)]
		state.mu.Unlock()
		secrets = t.Secrets
		readOnlyMCP = t.ReadOnlyMCP
		mcpPolicies = t.MCPToolPolicies
	}
	rawTitle := permissionRawTitle(in.ToolCall, snapshot)
	p := port.Permission{
		ToolCallID: strings.TrimSpace(string(in.ToolCall.ToolCallId)),
		Kind:       c.permissionKind(in.ToolCall, rawTitle, snapshot),
	}
	for _, o := range in.Options {
		p.Options = append(p.Options, native.PermissionOption{ID: string(o.OptionId), Name: o.Name, Kind: string(o.Kind)})
	}
	if state != nil {
		p.MCP = state.mcpToolIdentity(c.runtimeID, p.ToolCallID, in.ToolCall.Meta, in.ToolCall.RawInput)
		p.ReadOnlyMCP = isTrustedReadOnlyMCP(c.runtimeID, readOnlyMCP, in.ToolCall, snapshot)
		if !p.ReadOnlyMCP && (p.MCP != nil || snapshot.MCP != nil || hasNativeMCPMarker(c.runtimeID, in.ToolCall.Meta, rawTitle)) {
			p.UntrustedMCP = true
		}
		if p.MCP != nil && len(mcpPolicies) > 0 {
			p.PolicyHint = resolveMCPPolicyHint(mcpPolicies, p.MCP)
		}
	}
	rawInput := boundedPermissionInput(in.ToolCall, in.Meta, snapshot.Data)
	p.InputSHA256 = native.CanonicalPermissionInputSHA256(rawInput)
	p.Input = redact(rawInput, secrets)
	reason := extractPermissionReason(in.Meta)
	if reason == "" {
		reason = extractInputReason(rawInput)
	}
	p.Reason = redact(reason, secrets)
	p.ToolName = stablePermissionToolName(metaToolName(in.ToolCall.Meta), rawTitle, p.Kind)
	targetSummary := permissionTargetSummary(p.Input)
	p.Title = redact(formatPermissionTitle(rawTitle, in.Meta, p.Kind, targetSummary, p.Reason), secrets)
	return p
}

func permissionRawTitle(tool acp.ToolCallUpdate, snapshot toolSnapshot) string {
	if tool.Title != nil && strings.TrimSpace(*tool.Title) != "" {
		return strings.TrimSpace(*tool.Title)
	}
	if strings.TrimSpace(snapshot.Title) != "" {
		return strings.TrimSpace(snapshot.Title)
	}
	return metaToolName(tool.Meta)
}

func metaToolName(meta map[string]any) string {
	if name := strings.TrimSpace(stringValue(meta["toolName"])); name != "" {
		return name
	}
	for _, key := range []string{"claudeCode", "fusion/dsh-tool"} {
		fields, ok := meta[key].(map[string]any)
		if !ok {
			continue
		}
		for _, field := range []string{"toolName", "name"} {
			if name := strings.TrimSpace(stringValue(fields[field])); name != "" {
				return name
			}
		}
	}
	return ""
}

func stablePermissionToolName(metaTool, rawTitle, kind string) string {
	if metaTool != "" {
		return metaTool
	}
	if rawTitle != "" {
		return rawTitle
	}
	if kind != "" {
		return kind
	}
	return "Permission required"
}

func isTrustedReadOnlyMCP(runtimeID string, readOnly map[string]map[string]bool, tool acp.ToolCallUpdate, snapshot toolSnapshot) bool {
	if len(readOnly) == 0 {
		return false
	}
	if snapshot.MCP != nil && readOnly[snapshot.MCP.Server][snapshot.MCP.Tool] {
		return true
	}
	identities := make([]native.MCPToolIdentity, 0, len(readOnly))
	for server := range readOnly {
		identities = append(identities, native.MCPToolIdentity{Server: server})
	}
	server, toolName := harness.NativeMCPTool(runtimeID, tool.Meta, tool.RawInput, identities)
	return server != "" && toolName != "" && readOnly[server][toolName]
}

func hasNativeMCPMarker(runtimeID string, meta map[string]any, title string) bool {
	if meta["fusion.io/mcp"] != nil || meta["is_mcp_tool_call"] == true || meta["provenance"] == "mcp" {
		return true
	}
	if name, _ := meta["toolName"].(string); strings.HasPrefix(name, "mcp__") {
		return true
	}
	if runtimeID == "pi" && strings.HasPrefix(title, "mcp_") {
		return true
	}
	return hasPrefixedMetaToolName(meta)
}

func hasPrefixedMetaToolName(meta map[string]any) bool {
	for _, key := range []string{"claudeCode", "fusion/dsh-tool"} {
		fields, ok := meta[key].(map[string]any)
		if !ok {
			continue
		}
		for _, field := range []string{"toolName", "name"} {
			if name, _ := fields[field].(string); strings.HasPrefix(name, "mcp__") {
				return true
			}
		}
	}
	return false
}

func boundedPermissionInput(tool acp.ToolCallUpdate, reqMeta map[string]any, snapshotData json.RawMessage) string {
	encoded := marshalNonEmptyRawInput(tool.RawInput)
	if len(encoded) == 0 && reqMeta["codex"] != nil {
		encoded, _ = json.Marshal(reqMeta["codex"])
	}
	if len(encoded) == 0 {
		encoded = extractToolCallUpdateInput(tool)
	}
	if len(encoded) == 0 && len(snapshotData) > 0 {
		encoded = extractSnapshotInput(snapshotData)
	}
	return truncateUTF8Bytes(string(encoded), maxPermissionInputBytes)
}

func marshalNonEmptyRawInput(rawInput any) []byte {
	if rawInput == nil {
		return nil
	}
	encoded, err := json.Marshal(rawInput)
	if err != nil {
		return nil
	}
	trimmed := strings.TrimSpace(string(encoded))
	if trimmed == "" || trimmed == "null" || trimmed == "{}" || trimmed == `""` {
		return nil
	}
	return encoded
}

func extractToolCallUpdateInput(tool acp.ToolCallUpdate) []byte {
	summary := map[string]any{}
	if locs := extractToolLocations(tool.Locations); len(locs) > 0 {
		summary["locations"] = locs
	}
	if diffs := extractToolDiffs(tool.Content); len(diffs) > 0 {
		summary["diffs"] = diffs
	}
	if len(summary) == 0 {
		return nil
	}
	encoded, _ := json.Marshal(summary)
	return encoded
}

func extractToolLocations(locations []acp.ToolCallLocation) []map[string]string {
	if len(locations) == 0 {
		return nil
	}
	locs := make([]map[string]string, 0, len(locations))
	for _, loc := range locations {
		if loc.Path == "" {
			continue
		}
		locs = append(locs, map[string]string{"path": loc.Path})
	}
	return locs
}

func extractToolDiffs(content []acp.ToolCallContent) []toolDiff {
	if len(content) == 0 {
		return nil
	}
	var diffs []toolDiff
	for _, item := range content {
		if item.Diff == nil || item.Diff.Path == "" {
			continue
		}
		diff := toolDiff{Path: item.Diff.Path, NewText: item.Diff.NewText}
		if item.Diff.OldText != nil {
			diff.OldText = *item.Diff.OldText
		}
		diffs = append(diffs, diff)
	}
	return diffs
}

func extractSnapshotInput(raw json.RawMessage) []byte {
	var parsed struct {
		Input     string              `json:"input"`
		Diffs     json.RawMessage     `json:"diffs"`
		Locations []map[string]string `json:"locations"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return nil
	}
	trimmedInput := strings.TrimSpace(parsed.Input)
	if trimmedInput != "" && len(parsed.Diffs) <= 2 && len(parsed.Locations) == 0 && json.Valid([]byte(trimmedInput)) {
		return []byte(trimmedInput)
	}
	summary := map[string]any{}
	if parsed.Input != "" {
		summary["input"] = parsed.Input
	}
	if len(parsed.Diffs) > 2 {
		summary["diffs"] = parsed.Diffs
	}
	if len(parsed.Locations) > 0 {
		summary["locations"] = parsed.Locations
	}
	if len(summary) == 0 {
		return nil
	}
	encoded, _ := json.Marshal(summary)
	return encoded
}

// DSH 不提供 kind 时默认按执行裁决；仅当前 turn 的可信 MCP 身份可放行。
func (c *Client) permissionKind(tool acp.ToolCallUpdate, rawTitle string, snapshot toolSnapshot) string {
	if tool.Kind != nil && *tool.Kind != "" {
		return string(*tool.Kind)
	}
	if c.runtimeID != "deepseek" {
		return ""
	}
	if snapshot.MCP != nil || hasNativeMCPMarker(c.runtimeID, tool.Meta, rawTitle) {
		return "other"
	}
	name := strings.ToLower(strings.TrimSpace(rawTitle))
	if name == "" {
		name = strings.ToLower(strings.TrimSpace(snapshot.Title))
	}
	switch name {
	case "write", "edit", "write_file", "edit_file", "apply_patch":
		return "edit"
	case "read", "read_file", "grep", "find", "ls":
		return "read"
	default:
		return "execute"
	}
}

func resolveMCPPolicyHint(policies map[string]port.MCPServerToolPolicy, mcp *native.MCPToolIdentity) string {
	if len(policies) == 0 || mcp == nil {
		return ""
	}
	for _, key := range []string{mcp.Server, mcp.ID} {
		if key == "" {
			continue
		}
		pol, ok := policies[key]
		if !ok {
			continue
		}
		if hint := pol.Tools[mcp.Tool]; hint == "allow" || hint == "ask" {
			return hint
		}
		if pol.Default == "allow" || pol.Default == "ask" {
			return pol.Default
		}
		return ""
	}
	return ""
}
