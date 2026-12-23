package flowregistry

import (
	"encoding/json"
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
)

func TestFlowEmployeeSourcePersistsAndRejectsOverrides(t *testing.T) {
	registry := NewMemory()
	spec := Spec{Title: "Employee flow", WorkNodes: []flowspec.WorkNode{{ID: "review", Title: "Review", Kind: flowspec.WorkNodeGenerated, Employee: &flowspec.EmployeeReference{ID: "employee"}, Outputs: []string{"report"}}}}
	draft, err := registry.SaveDraft(t.Context(), SaveDraftRequest{WorkspaceID: "ws", Name: "employee-flow", Spec: spec})
	if err != nil {
		t.Fatal(err)
	}
	spec.WorkNodes[0].Employee.ID = "other"
	if draft.Draft.Spec.WorkNodes[0].Employee.ID != "employee" {
		t.Fatal("Flow draft shares employee reference")
	}
	published, err := registry.Publish(t.Context(), PublishRequest{WorkspaceID: "ws", Name: "employee-flow", ExpectedRevision: draft.Draft.Revision, ExpectedTagRevision: draft.TagRevision, Version: "1.0.0", Notes: "employee", UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	content, _ := json.Marshal(published.Releases[0].Spec)
	var decoded Spec
	if err := json.Unmarshal(content, &decoded); err != nil || decoded.WorkNodes[0].Employee.ID != "employee" {
		t.Fatalf("round trip = %#v, %v", decoded, err)
	}
	decoded.WorkNodes[0].Model = "override"
	if ValidateSpec(decoded) || ValidateDraftSpec(decoded) {
		t.Fatal("employee model override accepted")
	}
}
