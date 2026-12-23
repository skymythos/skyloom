package flowspec

import (
	"encoding/json"
	"testing"

	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func TestEmployeeSourceRoundTripAndIsolation(t *testing.T) {
	node := WorkNode{ID: "review", Title: "Review", Kind: WorkNodeGenerated, Employee: &EmployeeReference{ID: "employee-one"}, Outputs: []string{"report"}}
	content, err := json.Marshal(node)
	if err != nil {
		t.Fatal(err)
	}
	var got WorkNode
	if err := json.Unmarshal(content, &got); err != nil || got.Employee == nil || got.Employee.ID != node.Employee.ID || !ValidEmployeeSource(got) {
		t.Fatalf("round trip = %#v, %v", got, err)
	}
	copy := CloneEmployee(got.Employee)
	copy.ID = "other"
	if got.Employee.ID != "employee-one" || CloneEmployee(nil) != nil {
		t.Fatal("employee clone shares identity pointer")
	}
	if err := json.Unmarshal([]byte(`{"employee":{"id":"one","owner":"another"}}`), &got); err == nil {
		t.Fatal("accepted caller-controlled owner")
	}
}

func TestEmployeeSourceRejectsLocalOverrides(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*WorkNode)
	}{
		{"empty ID", func(n *WorkNode) { n.Employee.ID = "" }},
		{"whitespace ID", func(n *WorkNode) { n.Employee.ID = " x " }},
		{"prompt", func(n *WorkNode) { n.Prompt = "override" }},
		{"model", func(n *WorkNode) { n.Model = "override" }},
		{"runtime", func(n *WorkNode) { n.AgentRuntime.Name = "codex" }},
		{"skills", func(n *WorkNode) { n.Skills = []string{"a"} }},
		{"mcp", func(n *WorkNode) { n.MCP = []string{"a"} }},
		{"hooks", func(n *WorkNode) { n.Hooks = []executionmanifest.RuntimeHook{{}} }},
		{"subagents", func(n *WorkNode) { n.Subagents = []executionmanifest.Subagent{{}} }},
		{"environment", func(n *WorkNode) { n.Environment = []executionmanifest.EnvironmentVariable{{}} }},
		{"caches", func(n *WorkNode) { n.Caches = []executionmanifest.VersionReference{{}} }},
		{"max turns", func(n *WorkNode) { n.AttemptBudget.MaxTurns = 1 }},
		{"max tokens", func(n *WorkNode) { n.AttemptBudget.MaxTokens = 1 }},
		{"max cost", func(n *WorkNode) { n.AttemptBudget.MaxCost = &executionmanifest.Money{Amount: "1"} }},
		{"interaction", func(n *WorkNode) { n.Interaction.Questions.Enabled = true }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			node := WorkNode{Employee: &EmployeeReference{ID: "employee"}}
			tc.mutate(&node)
			if ValidEmployeeSource(node) {
				t.Fatal("accepted local override")
			}
		})
	}
	if !ValidEmployeeSource(WorkNode{Prompt: "embedded"}) {
		t.Fatal("changed embedded validation")
	}
	if !ValidEmployeeSource(WorkNode{Employee: &EmployeeReference{ID: "employee"}, AttemptBudget: executionmanifest.AttemptBudget{Timeout: "PT30M"}}) {
		t.Fatal("rejected node timeout")
	}
}
