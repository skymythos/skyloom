package taskcontract

import (
	"encoding/json"
	"testing"
)

func TestSnapshotKeepsEmptyCollectionsAsArrays(t *testing.T) {
	value := Snapshot{TaskID: "task-1", WorkspaceID: "workspace-1", WorkNodes: []StageSnapshot{}}
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"worknodes":[]`, `"flowInputs":{}`, `"documents":[]`, `"workItems":[]`, `"entries":[]`} {
		if !contains(string(encoded), field) {
			t.Fatalf("snapshot wire missing %s: %s", field, encoded)
		}
	}
}

func TestEventWireIncludesContentAndProjection(t *testing.T) {
	value := Event{Seq: 7, TaskID: "task-1", Type: "worknode.completed", WorkNodeID: "review", Content: &EventContentRef{ID: "c1", Size: 4}, Snapshot: &Snapshot{TaskID: "task-1", WorkspaceID: "w1", WorkNodes: []StageSnapshot{}}}
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"seq":7`, `"workNodeId":"review"`, `"content"`, `"snapshot"`, `"worknodes":[]`} {
		if !contains(string(encoded), field) {
			t.Fatalf("event wire missing %s: %s", field, encoded)
		}
	}
	if contains(string(encoded), `"stageId"`) {
		t.Fatalf("event wire retained obsolete stageId: %s", encoded)
	}
	var restored Event
	if err = json.Unmarshal(encoded, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.WorkNodeID != value.WorkNodeID {
		t.Fatalf("restored WorkNodeID = %q, want %q", restored.WorkNodeID, value.WorkNodeID)
	}
}

func contains(value, want string) bool {
	for i := 0; i+len(want) <= len(value); i++ {
		if value[i:i+len(want)] == want {
			return true
		}
	}
	return false
}

func TestSnapshotCloneOwnsSupportedProtocolsAndPreservesAbsence(t *testing.T) {
	source := Snapshot{Model: ModelSelection{SupportedProtocols: []string{"openai-responses"}}}
	cloned := source.Clone()
	cloned.Model.SupportedProtocols[0] = "anthropic-messages"
	if source.Model.SupportedProtocols[0] != "openai-responses" {
		t.Fatal("clone mutated original model capabilities")
	}
	if (Snapshot{}).Clone().Model.SupportedProtocols != nil {
		t.Fatal("legacy absent capabilities became explicit")
	}
	empty := Snapshot{Model: ModelSelection{SupportedProtocols: []string{}}}.Clone()
	if empty.Model.SupportedProtocols == nil {
		t.Fatal("explicit empty capabilities became legacy absence")
	}
}

func TestSnapshotCloneOwnsConnectorSelections(t *testing.T) {
	source := Snapshot{ConnectorSelections: []ConnectorSelection{{CapabilityID: "public/issues", Slot: "jira", ConnectorID: "work"}}}
	cloned := source.Clone()
	cloned.ConnectorSelections[0].ConnectorID = "other"
	if source.ConnectorSelections[0].ConnectorID != "work" || (Snapshot{}).Clone().ConnectorSelections != nil {
		t.Fatal("snapshot clone changed the original Connector choice or legacy absence")
	}
}
