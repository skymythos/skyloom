package stageregistry

import (
	"encoding/json"
	"errors"
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
)

func TestEmployeeWorkNodeDraftPublishAndClone(t *testing.T) {
	registry := NewMemory()
	spec := Spec{Title: "Review", Employee: &flowspec.EmployeeReference{ID: "employee-one"}, UnitGate: "review", Timeout: "PT30M"}
	draft, err := registry.SaveDraft(t.Context(), SaveDraftRequest{WorkspaceID: "ws", Name: "employee-review", Spec: spec})
	if err != nil {
		t.Fatal(err)
	}
	spec.Employee.ID = "changed"
	if draft.Draft.Spec.Employee.ID != "employee-one" {
		t.Fatal("draft shares source employee pointer")
	}
	published, err := registry.Publish(t.Context(), PublishRequest{WorkspaceID: "ws", Name: "employee-review", ExpectedRevision: draft.Draft.Revision, ExpectedTagRev: draft.TagRev, Version: "1.0.0", Notes: "employee", UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	release := published.Releases[0]
	encoded, err := json.Marshal(release.Spec)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Spec
	if err := json.Unmarshal(encoded, &decoded); err != nil || decoded.Employee == nil || decoded.Employee.ID != "employee-one" {
		t.Fatalf("round trip = %#v, %v", decoded, err)
	}
	original, _ := specDigest(decoded)
	decoded.Employee.ID = "different"
	changed, _ := specDigest(decoded)
	if original != release.Digest || original == changed {
		t.Fatal("employee reference not included in release digest")
	}
	if err := json.Unmarshal([]byte(`{"employee":{"id":"one","ownerUserId":"foreign"}}`), &decoded); err == nil {
		t.Fatal("accepted injected employee owner")
	}
}

func TestEmployeeWorkNodeRejectsLocalConfiguration(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Spec)
	}{
		{"id", func(s *Spec) { s.Employee.ID = "" }},
		{"prompt", func(s *Spec) { s.Prompt = "override" }},
		{"model", func(s *Spec) { s.Model = "override" }},
		{"runtime", func(s *Spec) { s.AgentRuntime.Name = "codex" }},
		{"skills", func(s *Spec) { s.Skills = []string{"override"} }},
		{"mcp", func(s *Spec) { s.MCP = []string{"override"} }},
		{"subagents enabled", func(s *Spec) { s.AllowSubagents = true }},
		{"subagents", func(s *Spec) { s.Subagents = []SubagentSpec{{Name: "override"}} }},
		{"budget", func(s *Spec) { s.AttemptBudget.MaxTurns = 1 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := Spec{Title: "Review", UnitGate: "review", Employee: &flowspec.EmployeeReference{ID: "employee"}}
			tc.mutate(&spec)
			if err := ValidateSpec(spec); !errors.Is(err, ErrInvalid) {
				t.Fatalf("override accepted: %v", err)
			}
		})
	}
	if err := ValidateSpec(Spec{Title: "Review", UnitGate: "review"}); !errors.Is(err, ErrInvalid) {
		t.Fatal("embedded node no longer requires model and prompt")
	}
}
