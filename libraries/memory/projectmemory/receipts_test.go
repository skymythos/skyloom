package projectmemory

import (
	"errors"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestMutationReplayCannotResurrectDeletedMemoryOrOverwriteCorrection(t *testing.T) {
	backend, err := newTestBackend(t, testConfig{})
	if err != nil {
		t.Fatal(err)
	}
	scope := Scope{UserID: "alice", WorkspaceID: "workspace", ProjectID: "project"}
	create := Command{Operation: "project.memory.upsert", Scope: scope, IdempotencyKey: "create", Memory: api.ProjectMemory{ID: "logical-id", Title: "Rule", Content: "Original"}}
	first, err := backend.ApplyProjectMemory(t.Context(), create)
	if err != nil {
		t.Fatal(err)
	}
	edit := create
	edit.IdempotencyKey = "edit"
	edit.ExpectedRevision = first.Revision
	edit.Memory.Content = "Manual correction"
	updated, err := backend.ApplyProjectMemory(t.Context(), edit)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := backend.ApplyProjectMemory(t.Context(), create)
	if err != nil || replay.Content != updated.Content {
		t.Fatalf("correction overwritten: %+v %v", replay, err)
	}
	remove := Command{Operation: "project.memory.delete", Scope: scope, IdempotencyKey: "delete", ExpectedRevision: updated.Revision, Memory: api.ProjectMemory{ID: first.ID}}
	if _, err = backend.ApplyProjectMemory(t.Context(), remove); err != nil {
		t.Fatal(err)
	}
	if _, err = backend.ApplyProjectMemory(t.Context(), remove); err != nil {
		t.Fatalf("delete replay: %v", err)
	}
	if _, err = backend.ApplyProjectMemory(t.Context(), create); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted memory resurrected: %v", err)
	}
	create.Memory.Content = "Changed request"
	if _, err = backend.ApplyProjectMemory(t.Context(), create); !errors.Is(err, ErrConflict) {
		t.Fatalf("command collision: %v", err)
	}
}
