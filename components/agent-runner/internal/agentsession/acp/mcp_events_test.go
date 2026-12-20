package acpbot

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"

	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
)

func TestNativeMCPIdentityUsesFrozenServersAndStructuredMetadata(t *testing.T) {
	for _, runtimeID := range []string{"pi", "claude", "codex", "deepseek", "qwen"} {
		t.Run(runtimeID, func(t *testing.T) {
			var events []native.Event
			active := &turnState{mcpServers: []native.MCPToolIdentity{{Server: "selected-one", ID: "asset-a", ReleaseVersion: "v3", Name: "Search"}}}
			client := NewClient(runtimeID, &harness.Configuration{}, port.Observer{Current: func() *port.Turn {
				return &port.Turn{MCPServers: active.mcpServers, Emit: func(event native.Event) error { events = append(events, event); return nil }}
			}}, nil)
			meta, raw := testNativeMCPFields(runtimeID, "selected-one", "search")
			meta["Authorization"] = "secret"
			call := &acp.SessionUpdateToolCall{ToolCallId: "call-a", Title: "not an identity", Meta: meta, RawInput: raw, Status: "in_progress"}
			if err := client.SessionUpdate(t.Context(), acp.SessionNotification{Update: acp.SessionUpdate{ToolCall: call}}); err != nil {
				t.Fatal(err)
			}
			status := acp.ToolCallStatus("failed")
			if err := client.SessionUpdate(t.Context(), acp.SessionNotification{Update: acp.SessionUpdate{ToolCallUpdate: &acp.SessionToolCallUpdate{ToolCallId: "call-a", Status: &status}}}); err != nil {
				t.Fatal(err)
			}
			if len(events) != 2 || events[0].MCP == nil || events[1].MCP == nil || *events[0].MCP != *events[1].MCP || events[1].MCP.ID != "asset-a" || events[1].MCP.Tool != "search" || events[1].Status != "failed" {
				t.Fatalf("MCP identity changed or lost: %+v", events)
			}
			encoded, _ := json.Marshal(events)
			if strings.Contains(string(encoded), "secret") || strings.Contains(string(encoded), "Authorization") {
				t.Fatal("MCP credentials entered observed identity")
			}
		})
	}
}

func testNativeMCPFields(runtimeID, server, tool string) (map[string]any, any) {
	switch runtimeID {
	case "pi":
		return map[string]any{"fusion.io/mcp": map[string]any{"server": server, "tool": tool}}, nil
	case "claude":
		return map[string]any{"claudeCode": map[string]any{"toolName": "mcp__" + server + "__" + tool}}, nil
	case "deepseek":
		return map[string]any{"fusion/dsh-tool": map[string]any{"name": "mcp__" + server + "__" + tool}}, nil
	case "qwen":
		return map[string]any{"provenance": "mcp", "toolName": "mcp__" + server + "__" + tool}, nil
	default:
		return map[string]any{"is_mcp_tool_call": true}, map[string]any{"server": server, "tool": tool}
	}
}

func TestNativeMCPIdentityRejectsUnknownAmbiguousAndUnstructuredNames(t *testing.T) {
	servers := []native.MCPToolIdentity{{ID: "a", Server: "a", ReleaseVersion: "1"}, {ID: "b", Server: "a__b", ReleaseVersion: "1"}}
	active := &turnState{mcpServers: servers}
	for _, runtimeID := range []string{"pi", "claude", "codex", "deepseek", "qwen", "unknown"} {
		meta, raw := testNativeMCPFields(runtimeID, "foreign", "search")
		if got := active.mcpToolIdentity(runtimeID, "tool", meta, raw); got != nil {
			t.Fatalf("unknown %s server acquired identity: %+v", runtimeID, got)
		}
		if got := active.mcpToolIdentity(runtimeID, "tool", nil, map[string]any{"server": "a", "tool": "search"}); got != nil {
			t.Fatalf("unstructured %s identity: %+v", runtimeID, got)
		}
	}
	meta, raw := testNativeMCPFields("claude", "a__b", "search")
	if active.mcpToolIdentity("claude", "tool", meta, raw) != nil {
		t.Fatal("ambiguous Claude server prefix acquired identity")
	}
	for _, tool := range []string{"", "bad\nname", strings.Repeat("a", 257)} {
		meta, raw = testNativeMCPFields("pi", "a", tool)
		if active.mcpToolIdentity("pi", "tool", meta, raw) != nil {
			t.Fatalf("invalid tool acquired identity: %q", tool)
		}
	}
}

func TestNativeMCPIdentityCannotRetargetAnObservedCall(t *testing.T) {
	first := &native.MCPToolIdentity{ID: "asset-a", Server: "a", ReleaseVersion: "1", Tool: "search"}
	active := &turnState{tools: map[string]toolSnapshot{"call": {MCP: first}}, mcpServers: []native.MCPToolIdentity{{ID: "asset-b", Server: "b", ReleaseVersion: "1"}}}
	meta, raw := testNativeMCPFields("codex", "b", "write")
	identity := active.mcpToolIdentity("codex", "call", meta, raw)
	if identity == nil || *identity != *first || identity == first {
		t.Fatalf("observed call changed owner: %+v", identity)
	}
	identity.ID = "mutated"
	if first.ID != "asset-a" {
		t.Fatal("returned identity aliases the call snapshot")
	}
}

func TestCodexMCPResultErrorCannotAppearSuccessful(t *testing.T) {
	for _, output := range []any{map[string]any{"result": map[string]any{"isError": true}}, map[string]any{"error": map[string]any{"message": "private-token"}}} {
		if harness.ObservedMCPStatus("codex", "completed", output) != "failed" {
			t.Fatal("MCP error appeared successful")
		}
	}
	for _, tc := range []struct {
		runtime, status string
		output          any
	}{{"codex", "completed", map[string]any{"result": map[string]any{"isError": false}}}, {"pi", "completed", nil}, {"codex", "in_progress", nil}} {
		if harness.ObservedMCPStatus(tc.runtime, tc.status, tc.output) != tc.status {
			t.Fatal("non-error MCP status changed")
		}
	}
}
