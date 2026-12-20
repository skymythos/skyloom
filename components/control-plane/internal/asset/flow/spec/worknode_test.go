package flowspec

import (
	"encoding/json"
	"testing"
)

func TestStageJSONKeepsRuntimeIDCompatibility(t *testing.T) {
	var worknode WorkNode
	legacy := `{"id":"implement","title":"Implement","kind":"inline","model":"coding","agentRuntime":"codex","outputs":[]}`
	if err := json.Unmarshal([]byte(legacy), &worknode); err != nil {
		t.Fatal(err)
	}
	if worknode.AgentRuntime.Name != "codex" {
		t.Fatalf("runtime = %#v", worknode.AgentRuntime)
	}
	content, err := json.Marshal(worknode)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != legacy {
		t.Fatalf("worknode JSON = %s, want legacy canonical JSON %s", content, legacy)
	}
}
