package automation

import (
	"slices"
	"strings"
	"testing"
)

func TestNodeMCPAllowedToolsValidationAndDeterministicFreeze(t *testing.T) {
	const mcpRef = "mcp/0b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d9e@1.0.0"
	caps := []Capability{{
		Kind:   CapabilityMCP,
		Ref:    mcpRef,
		SHA256: strings.Repeat("a", 64),
		Name:   "github",
	}}

	t.Run("accepts subset and preserves deterministic order", func(t *testing.T) {
		defA := testDefinition()
		defA.Graph.WorkNodes[0].Capabilities = []string{mcpRef}
		defA.Graph.WorkNodes[0].MCPAllowedTools = map[string][]string{
			mcpRef: {"list_issues", "get_issue"},
		}
		revA, err := Freeze(defA, caps)
		if err != nil {
			t.Fatalf("Freeze(defA) failed: %v", err)
		}
		if err := Verify(revA); err != nil {
			t.Fatalf("Verify(revA) failed: %v", err)
		}
		got := revA.Definition.Graph.WorkNodes[0].MCPAllowedTools[mcpRef]
		if !slices.Equal(got, []string{"get_issue", "list_issues"}) {
			t.Fatalf("expected sorted allowed tools, got %v", got)
		}

		defB := testDefinition()
		defB.Graph.WorkNodes[0].Capabilities = []string{mcpRef}
		defB.Graph.WorkNodes[0].MCPAllowedTools = map[string][]string{
			mcpRef: {"get_issue", "list_issues"},
		}
		revB, err := Freeze(defB, caps)
		if err != nil {
			t.Fatalf("Freeze(defB) failed: %v", err)
		}
		if revA.Digest != revB.Digest {
			t.Fatalf("expected identical digest regardless of tool order, got %s vs %s", revA.Digest, revB.Digest)
		}
	})

	t.Run("preserves explicit empty slice for deny all", func(t *testing.T) {
		def := testDefinition()
		def.Graph.WorkNodes[0].Capabilities = []string{mcpRef}
		def.Graph.WorkNodes[0].MCPAllowedTools = map[string][]string{
			mcpRef: {},
		}
		rev, err := Freeze(def, caps)
		if err != nil {
			t.Fatalf("Freeze failed: %v", err)
		}
		if err := Verify(rev); err != nil {
			t.Fatalf("Verify failed: %v", err)
		}
		got, exists := rev.Definition.Graph.WorkNodes[0].MCPAllowedTools[mcpRef]
		if !exists || got == nil || len(got) != 0 {
			t.Fatalf("expected non-nil empty slice preserved, got exists=%v val=%#v", exists, got)
		}
	})

	invalidCases := []struct {
		name    string
		allowed map[string][]string
	}{
		{
			name:    "unreferenced mcp ref",
			allowed: map[string][]string{"mcp/11111111-1111-1111-1111-111111111111@1.0.0": {"post_message"}},
		},
		{
			name:    "non-mcp ref",
			allowed: map[string][]string{"skill/0b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d9e@1.0.0": {"run"}},
		},
		{
			name:    "nil slice",
			allowed: map[string][]string{mcpRef: nil},
		},
		{
			name:    "invalid tool name",
			allowed: map[string][]string{mcpRef: {"bad tool name"}},
		},
		{
			name:    "duplicate tool name",
			allowed: map[string][]string{mcpRef: {"get_issue", "get_issue"}},
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			def := testDefinition()
			def.Graph.WorkNodes[0].Capabilities = []string{mcpRef}
			def.Graph.WorkNodes[0].MCPAllowedTools = tc.allowed
			if _, err := Freeze(def, caps); err == nil {
				t.Fatalf("expected Freeze error for %s, got nil", tc.name)
			}
		})
	}
}

func TestNodeMCPToolPoliciesValidationForManagedAgents(t *testing.T) {
	const mcpRef = "mcp/0b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d9e@1.0.0"
	caps := []Capability{{
		Kind:   CapabilityMCP,
		Ref:    mcpRef,
		SHA256: strings.Repeat("a", 64),
		Name:   "github",
	}}
	digest := "sha256:" + strings.Repeat("a", 64)
	policies := map[string]map[string]string{mcpRef: {"list_issues": "allow", "delete_issue": "deny"}}

	t.Run("accepts frozen managed agent execution node with MCPToolPolicies", func(t *testing.T) {
		author := testDefinition()
		author.AuthoringVersion = ManagedAgentAuthoring
		author.Graph.WorkNodes = []Node{{
			ID:              "step1",
			Name:            "Step 1",
			Task:            "Handle issues",
			Timeout:         "1m",
			Retries:         "0",
			ManagedAgentRef: &ManagedAgentReference{AgentID: "ma-1", Version: 1},
		}}
		exec := author
		exec.Graph.WorkNodes = []Node{{
			ID:              "step1",
			Name:            "Step 1",
			Task:            "Handle issues",
			Prompt:          "Handle issues",
			Timeout:         "1m",
			Retries:         "0",
			Model:           "gw::model",
			ModelMode:       "fixed",
			RuntimeID:       "claude",
			ExecutionDigest: digest,
			ManagedAgentRef: &ManagedAgentReference{AgentID: "ma-1", Version: 1},
			Capabilities:    []string{mcpRef},
			MCPToolPolicies: policies,
		}}

		rev, err := FreezeManaged(exec, author, caps)
		if err != nil {
			t.Fatalf("FreezeManaged failed: %v", err)
		}
		if err := Verify(rev); err != nil {
			t.Fatalf("Verify failed: %v", err)
		}
	})

	t.Run("rejects MCPToolPolicies without frozen agent reference", func(t *testing.T) {
		def := testDefinition()
		def.Graph.WorkNodes[0].Capabilities = []string{mcpRef}
		def.Graph.WorkNodes[0].MCPToolPolicies = policies
		if _, err := Freeze(def, caps); err == nil {
			t.Fatal("expected Freeze error without frozen agent reference, got nil")
		}
	})
}
