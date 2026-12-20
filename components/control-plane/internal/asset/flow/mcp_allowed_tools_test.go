package flowregistry

import (
	"slices"
	"strings"
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
)

func TestFlowSpecMCPAllowedToolsNormalizeCloneAndValidate(t *testing.T) {
	valid := Spec{
		Title: "Triage Flow",
		WorkNodes: []flowspec.WorkNode{
			{
				ID:      "triage",
				Title:   "Triage",
				Kind:    flowspec.WorkNodeGenerated,
				Prompt:  "Triage tickets",
				Model:   "gateway/gpt-5",
				Outputs: []string{"summary"},
				MCP:     []string{"github@1.0.0", "slack@1.0.0"},
				MCPAllowedTools: map[string][]string{
					"github@1.0.0": {"get_issue"},
					"slack@1.0.0":  {},
				},
			},
		},
	}
	if !ValidateSpec(valid) {
		t.Fatal("expected valid generated flow spec with mcpAllowedTools")
	}

	cloned := cloneSpec(valid)
	cloned.WorkNodes[0].MCPAllowedTools["github@1.0.0"][0] = "mutated"
	if valid.WorkNodes[0].MCPAllowedTools["github@1.0.0"][0] != "get_issue" {
		t.Fatal("cloneSpec shared MCPAllowedTools slice with original")
	}
	if empty := cloned.WorkNodes[0].MCPAllowedTools["slack@1.0.0"]; empty == nil || len(empty) != 0 {
		t.Fatalf("cloneSpec lost explicit empty slice: %#v", empty)
	}

	tplSpec := Spec{
		Title: "Template Flow",
		WorkNodes: []flowspec.WorkNode{
			{
				ID:              "tpl",
				Title:           "Template",
				Kind:            flowspec.WorkNodeTemplate,
				Template:        &flowspec.WorkNodeReference{Name: "research", Version: "1.0.0", Digest: strings.Repeat("a", 64)},
				Outputs:         []string{"out"},
				MCP:             []string{"github@1.0.0"},
				MCPAllowedTools: map[string][]string{"github@1.0.0": {"get_issue"}},
			},
		},
	}
	normalized := NormalizeSpec(tplSpec)
	if normalized.WorkNodes[0].MCPAllowedTools != nil || !ValidateSpec(normalized) {
		t.Fatalf("expected NormalizeSpec to strip template mcpAllowedTools and validate, got %#v", normalized.WorkNodes[0].MCPAllowedTools)
	}

	invalid := cloneSpec(valid)
	invalid.WorkNodes[0].MCPAllowedTools = map[string][]string{"missing@1.0.0": {"tool"}}
	if ValidateSpec(invalid) {
		t.Fatal("expected ValidateSpec to reject unreferenced mcpAllowedTools key")
	}

	empInvalid := Spec{
		Title: "Employee Flow",
		WorkNodes: []flowspec.WorkNode{
			{
				ID:              "emp",
				Title:           "Employee",
				Kind:            flowspec.WorkNodeGenerated,
				Employee:        &flowspec.EmployeeReference{ID: "emp-1"},
				Outputs:         []string{"out"},
				MCPAllowedTools: map[string][]string{"github@1.0.0": {"get_issue"}},
			},
		},
	}
	if ValidateSpec(empInvalid) {
		t.Fatal("expected ValidateSpec to reject employee node with mcpAllowedTools")
	}
	if !slices.Equal(valid.WorkNodes[0].MCPAllowedTools["github@1.0.0"], []string{"get_issue"}) {
		t.Fatal("unexpected mutation on valid fixture")
	}
}
