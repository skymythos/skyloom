package personalmemory_test

import (
	"encoding/json"
	"testing"

	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

func TestOnlyLegacyEmptyTaskDeliveryReopens(t *testing.T) {
	_, _, eng, s, recStore := memorytest.NativeService(t)
	ctx := t.Context()
	request := nativeRequest()
	target := store.Scope{Owner: "alice", Agent: "worker", Kind: "employee"}.Normalize()
	request.Target = &target
	first, err := eng.Distill(ctx, request)
	if err != nil || len(first) != 1 {
		t.Fatalf("legacy delivery: %v %v", first, err)
	}
	doc, err := s.GetByID(ctx, target, first[0].NativeID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, target, doc.ID, doc.Revision, store.Actor{ID: "alice"}); err != nil {
		t.Fatal(err)
	}
	request.TaskExecution = true
	if replay, err := eng.Distill(ctx, request); err != nil || len(replay) != 0 {
		t.Fatalf("deleted method was recreated: %v %v", replay, err)
	}

	scope := projectmemory.Scope{UserID: "alice", WorkspaceID: "delivery", ProjectID: "memory"}
	rows, err := recStore.ListProjectMemories(ctx, scope, true)
	if err != nil || len(rows) != 1 {
		t.Fatalf("receipts: %v %v", rows, err)
	}
	receipt := rows[0]
	var fields map[string]any
	if err := json.Unmarshal([]byte(receipt.Content), &fields); err != nil {
		t.Fatal(err)
	}
	fields["ids"] = []string{}
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	receipt.Content = string(raw)
	_, err = recStore.ApplyProjectMemory(ctx, projectmemory.Command{
		Operation:        "project.memory.upsert",
		Scope:            scope,
		Memory:           receipt,
		ExpectedRevision: receipt.Revision,
		IdempotencyKey:   "legacy-empty-fixture",
	})
	if err != nil {
		t.Fatal(err)
	}
	request.TaskExecution = false
	if untouched, err := eng.Distill(ctx, request); err != nil || len(untouched) != 0 {
		t.Fatalf("non-task empty delivery changed: %v %v", untouched, err)
	}
	request.TaskExecution = true
	methods, err := eng.Distill(ctx, request)
	if err != nil || len(methods) != 1 {
		t.Fatalf("recover old empty receipt: %v %v", methods, err)
	}
	replayed, err := eng.Distill(ctx, request)
	if err != nil || len(replayed) != 1 || replayed[0].NativeID != methods[0].NativeID {
		t.Fatalf("method replay: %v %v", replayed, err)
	}
}
