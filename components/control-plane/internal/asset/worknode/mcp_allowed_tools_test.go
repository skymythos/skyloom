package stageregistry

import (
	"encoding/json"
	"slices"
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
)

func TestWorkNodeSpecMCPAllowedToolsValidationAndRoundTrip(t *testing.T) {
	spec := Spec{
		Title:    "Research",
		Model:    "gateway/gpt-5",
		MCP:      []string{"github@1.0.0", "slack@1.0.0"},
		UnitGate: "contract-check",
		Timeout:  "15 min",
		Prompt:   "Inspect issues.",
		MCPAllowedTools: map[string][]string{
			"github@1.0.0": {"get_issue", "list_issues"},
			"slack@1.0.0":  {},
		},
	}
	if err := ValidateSpec(spec); err != nil {
		t.Fatalf("ValidateSpec failed: %v", err)
	}

	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	var decoded Spec
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if !slices.Equal(decoded.MCPAllowedTools["github@1.0.0"], []string{"get_issue", "list_issues"}) {
		t.Fatalf("unexpected decoded github whitelist: %#v", decoded.MCPAllowedTools)
	}
	if empty, exists := decoded.MCPAllowedTools["slack@1.0.0"]; !exists || empty == nil || len(empty) != 0 {
		t.Fatalf("expected explicit empty slice preserved for slack, got exists=%v val=%#v", exists, empty)
	}

	invalidCases := []struct {
		name   string
		mutate func(*Spec)
	}{
		{
			name: "unreferenced mcp key",
			mutate: func(s *Spec) {
				s.MCPAllowedTools = map[string][]string{"jira@1.0.0": {"search"}}
			},
		},
		{
			name: "nil slice",
			mutate: func(s *Spec) {
				s.MCPAllowedTools = map[string][]string{"github@1.0.0": nil}
			},
		},
		{
			name: "invalid tool name",
			mutate: func(s *Spec) {
				s.MCPAllowedTools = map[string][]string{"github@1.0.0": {"bad tool"}}
			},
		},
		{
			name: "employee mixed with mcpAllowedTools",
			mutate: func(s *Spec) {
				s.Employee = &flowspec.EmployeeReference{ID: "emp-1"}
				s.Model = ""
				s.Prompt = ""
				s.MCP = nil
				s.MCPAllowedTools = map[string][]string{"github@1.0.0": {"get_issue"}}
			},
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			candidate := cloneSpec(spec)
			tc.mutate(&candidate)
			if err := ValidateSpec(candidate); err == nil {
				t.Fatalf("expected ValidateSpec failure for %s", tc.name)
			}
		})
	}
}
