package remotetask

import (
	"errors"
	"strings"
	"testing"
)

func TestPersistedJSONAcceptsWorkNodeIDAndRejectsStageID(t *testing.T) {
	var canonical struct {
		WorkNodeID string `json:"workNodeId"`
	}
	if err := decodePersistedJSON([]byte(`{"workNodeId":"review"}`), &canonical); err != nil || canonical.WorkNodeID != "review" {
		t.Fatalf("decode canonical workNodeId = %q, %v", canonical.WorkNodeID, err)
	}
	if err := decodePersistedJSON([]byte(`{"stageId":"review"}`), &canonical); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("decode obsolete stageId error = %v", err)
	}
}

func TestManagerRecordRepositoryUsesCASAndKeepsCacheConsistent(t *testing.T) {
	repository := newMemoryRecordRepository()
	manager := &Manager{repository: repository, ctx: t.Context(), records: map[string]persistedRecord{}}
	record := persistedRecord{TaskID: "task-1", WorkspaceID: "workspace-1", SandboxID: "sandbox-1"}
	if err := manager.addRecord(&record); err != nil {
		t.Fatal(err)
	}
	if record.Revision != 1 || manager.records[record.TaskID].Revision != 1 {
		t.Fatalf("created revisions = record:%d cache:%d", record.Revision, manager.records[record.TaskID].Revision)
	}

	stale := record
	record.Lost = true
	if err := manager.updateRecord(&record); err != nil {
		t.Fatal(err)
	}
	if record.Revision != 2 || !manager.records[record.TaskID].Lost {
		t.Fatalf("saved record = %#v", record)
	}
	stale.DeletionPending = true
	if err := manager.updateRecord(&stale); !errors.Is(err, errRecordConflict) {
		t.Fatalf("stale update error = %v, want revision conflict", err)
	}
	if manager.records[record.TaskID].DeletionPending {
		t.Fatal("stale update changed cache")
	}
	if err := manager.removeRecord(t.Context(), manager.records[record.TaskID]); err != nil {
		t.Fatal(err)
	}
	if _, exists := manager.records[record.TaskID]; exists {
		t.Fatal("deleted record remained in cache")
	}
}

func TestManagerLoadsRepositoryAndNormalizesLegacyGenerations(t *testing.T) {
	repository := newMemoryRecordRepository(persistedRecord{TaskID: "task-old", WorkspaceID: "workspace-1", SandboxID: "sandbox-old"})
	manager := &Manager{repository: repository, ctx: t.Context(), records: map[string]persistedRecord{}}
	if err := manager.load(); err != nil {
		t.Fatal(err)
	}
	record := manager.records["task-old"]
	if record.RuntimeGeneration != 1 || record.ActiveExecutionGeneration != 1 {
		t.Fatalf("normalized record = %#v", record)
	}
	if len(manager.taskOrder) != 1 || manager.taskOrder[0] != "task-old" {
		t.Fatalf("task order = %v", manager.taskOrder)
	}
}
