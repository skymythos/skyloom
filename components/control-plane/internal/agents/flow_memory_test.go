package agentsservice

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/records"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"
)

func TestFlowMemoryReviewAndFreeze(t *testing.T) {
	pgStore := coworkTestStore(t)
	backend := memstore.New()
	memory := FlowMemory{Store: pgStore, Backend: backend}
	ctx := t.Context()
	makeFlow := func(id string) automation.Definition {
		def, err := pgStore.SaveDefinition(ctx, automation.Definition{WorkspaceID: "w", ID: id, Graph: automation.Graph{WorkNodes: []automation.Node{{ID: "check"}}}}, 0)
		if err != nil {
			t.Fatal(err)
		}
		if err = pgStore.setFlowMemory(ctx, "w", id, true); err != nil {
			t.Fatal(err)
		}
		return def
	}
	a, b := makeFlow("a"), makeFlow("b")
	scope := flowMemoryScope("w", "a")
	saved, err := backend.Upsert(ctx, store.UpsertCommand{
		Scope: scope,
		Document: store.Document{
			Level:        store.LevelTopic,
			VirtualPath:  "methods/reconcile.md",
			Title:        "对账检查",
			Type:         store.TypeMethod,
			Status:       store.StatusActive,
			ReviewState:  store.ReviewCandidate,
			Enabled:      true,
			BodyMarkdown: "Reconcile the total against the source ledger.",
			Metadata: map[string]any{
				"stage":             "ready",
				"review_state":      flowMemoryCandidate,
				"source_run_id":     "run-a",
				"source_node_id":    "check",
				"source_attempt_id": "attempt-a",
				"source_generation": 1,
			},
		},
	})
	if err != nil {
		t.Fatalf("candidate: %v", err)
	}
	assertFlowMemory(t, &memory, a, 0)
	draft := flowMemoryItem(saved)
	cmd := FlowMemoryDecision{MemoryID: draft.ID, ExpectedRevision: draft.Revision, Decision: flowMemoryApproved}
	if _, err = memory.review(ctx, flowMemoryScope("w", "b"), "owner", cmd); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-flow review: %v", err)
	}
	approved, err := memory.review(ctx, scope, "owner", cmd)
	if err != nil || approved.Status != flowMemoryApproved || approved.SourceGeneration != 1 || approved.SourceAttemptID != "attempt-a" {
		t.Fatalf("approval: %+v %v", approved, err)
	}
	snapshot := assertFlowMemory(t, &memory, a, 1)
	assertFlowMemory(t, &memory, b, 0)
	cmd.Decision = flowMemoryRejected
	if _, err = memory.review(ctx, scope, "owner", cmd); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale decision: %v", err)
	}
	cmd.ExpectedRevision = approved.Revision
	if _, err = memory.review(ctx, scope, "owner", cmd); err != nil {
		t.Fatal(err)
	}
	assertFlowMemory(t, &memory, a, 0)
	nodes := attachFlowMemory(nil, snapshot)
	if len(nodes) != 1 || len(nodes[0].Memory) != 1 || nodes[0].Memory[0] != approved.FlowMemoryEntry {
		t.Fatalf("frozen dispatch: %+v", nodes)
	}
}

func assertFlowMemory(t *testing.T, memory *FlowMemory, flow automation.Definition, want int) *automation.FlowMemorySnapshot {
	t.Helper()
	snapshot, err := memory.freeze(t.Context(), flow)
	if err != nil || snapshot == nil || len(snapshot.Entries) != want {
		t.Fatalf("freeze %s: %+v %v, want %d entries", flow.ID, snapshot, err, want)
	}
	return snapshot
}

func TestFlowMemoryQueuesOnlySuccessfulPublishedRuns(t *testing.T) {
	pgStore := coworkTestStore(t)
	ctx := t.Context()
	for _, tc := range []struct {
		id, status    string
		memory, trial bool
	}{
		{id: "with-memory", status: "succeeded", memory: true},
		{id: "disabled", status: "succeeded"},
		{id: "trial", status: "succeeded", memory: true, trial: true},
		{id: "failed", status: "failed", memory: true},
	} {
		run := automation.Run{ID: tc.id, WorkspaceID: "w", DefinitionID: "flow", Status: "queued", CreatedBy: "owner", UpdatedAt: time.Now(), Trial: tc.trial}
		if tc.memory {
			run.Memory = &automation.FlowMemorySnapshot{Entries: []automation.FlowMemoryEntry{}}
		}
		if _, err := pgStore.CreateRun(ctx, run, tc.id, tc.id); err != nil {
			t.Fatal(err)
		}
		run.Status = tc.status
		if err := pgStore.UpdateRun(ctx, run, "queued", 1); err != nil {
			t.Fatal(err)
		}
	}
	var id string
	var count int
	err := pgStore.Pool.QueryRow(ctx, `SELECT min(run_id),count(*) FROM cowork_flow_memory_queue`).Scan(&id, &count)
	if err != nil || count != 1 || id != "with-memory" {
		t.Fatalf("queue: %s %d %v", id, count, err)
	}
}

type stubFlowDistiller struct {
	requests []personalmemory.DistillationRequest
	inner    personalmemory.Distiller
}

func (s *stubFlowDistiller) Distill(ctx context.Context, req personalmemory.DistillationRequest) ([]personalmemory.CandidateDraft, error) {
	s.requests = append(s.requests, req)
	if s.inner != nil {
		return s.inner.Distill(ctx, req)
	}
	return nil, nil
}

func TestFlowMemoryDistillProducesCandidateEntries(t *testing.T) {
	pgStore := coworkTestStore(t)
	ctx := t.Context()
	backend := memstore.New()
	recStore, err := records.New(ctx, pgStore.Pool)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := personalmemory.NewStoreEngine(backend, recStore)
	if err != nil {
		t.Fatal(err)
	}
	distiller := &stubFlowDistiller{inner: engine}
	memory := &FlowMemory{Store: pgStore, Backend: backend, Distiller: distiller}
	svc := &Service{Store: pgStore, Memory: memory}

	if _, err := pgStore.SaveDefinition(ctx, automation.Definition{
		WorkspaceID: "w",
		ID:          "flow-v2",
		Name:        "Flow V2",
		Graph:       automation.Graph{WorkNodes: []automation.Node{{ID: "step-1"}}},
	}, 0); err != nil {
		t.Fatal(err)
	}
	if err := pgStore.setFlowMemory(ctx, "w", "flow-v2", true); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	run := automation.Run{
		ID:                  "automation-ed7b54ff72d4b2ef48a0e95a874ca7d1",
		WorkspaceID:         "w",
		DefinitionID:        "flow-v2",
		Status:              "succeeded",
		ExecutionGeneration: 1,
		CreatedBy:           "owner",
		RunAs:               "owner",
		Memory:              &automation.FlowMemorySnapshot{Entries: []automation.FlowMemoryEntry{}},
		Nodes: []automation.NodeResult{{
			ID:         "step-1",
			Status:     "succeeded",
			Attempt:    1,
			AttemptID:  "attempt-0123456789abcdef0123456789abcdef",
			Generation: 1,
			FinishedAt: now,
			Output:     map[string]any{"result": "Reconciled 42 invoices."},
		}},
	}
	if err := memory.distillRun(ctx, run); err != nil {
		t.Fatalf("distillRun: %v", err)
	}
	if len(distiller.requests) != 1 || !distiller.requests[0].AutomationExecution {
		t.Fatalf("expected 1 automation distillation request, got %+v", distiller.requests)
	}
	owner := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"w"}}
	page, err := svc.ListFlowMemory(ctx, owner, "w", "flow-v2", "")
	if err != nil {
		t.Fatalf("ListFlowMemory: %v", err)
	}
	if !page.Enabled || len(page.Items) != 1 {
		t.Fatalf("expected 1 flow memory candidate, got %+v", page)
	}
	item := page.Items[0]
	if item.Status != flowMemoryCandidate || item.NodeID != "step-1" || item.SourceRunID != run.ID || item.SourceAttemptID != run.Nodes[0].AttemptID || item.SourceGeneration != 1 {
		t.Fatalf("unexpected candidate fields: %+v", item)
	}
}

func TestFlowMemoryEvidenceAcceptsManagedV2NodeFields(t *testing.T) {
	now := time.Now().UTC()
	run := automation.Run{
		ID:                  "automation-ed7b54ff72d4b2ef48a0e95a874ca7d1",
		WorkspaceID:         "w",
		DefinitionID:        "flow-v2",
		Status:              "succeeded",
		ExecutionGeneration: 1,
		Memory:              &automation.FlowMemorySnapshot{Entries: []automation.FlowMemoryEntry{}},
		Nodes: []automation.NodeResult{{
			ID:         "step-1",
			Status:     "succeeded",
			Attempt:    1,
			AttemptID:  "attempt-0123456789abcdef0123456789abcdef",
			Generation: 1,
			FinishedAt: now,
			Output:     map[string]any{"result": "Reconciled 42 invoices."},
		}},
	}
	distiller := &stubFlowDistiller{}
	memory := &FlowMemory{Backend: memstore.New(), Distiller: distiller}
	if err := memory.distillRun(t.Context(), run); err != nil {
		t.Fatalf("distillRun: %v", err)
	}
	if len(distiller.requests) != 1 {
		t.Fatalf("expected 1 distilled request, got %d", len(distiller.requests))
	}
	req := distiller.requests[0]
	if !req.AutomationExecution || req.Target == nil || req.Target.Agent != "flow-v2" {
		t.Fatalf("unexpected target/execution flag: %+v", req)
	}
	if req.Metadata["review_state"] != flowMemoryCandidate || req.Metadata["source_attempt_id"] != run.Nodes[0].AttemptID || req.Metadata["source_generation"] != uint64(1) {
		t.Fatalf("unexpected metadata: %+v", req.Metadata)
	}
	// Missing attemptId or generation must still be rejected.
	run.Nodes[0].AttemptID = ""
	if _, ok := flowMemoryEvidence(run, run.Nodes[0]); ok {
		t.Fatal("expected node without attemptId to be skipped")
	}
	run.Nodes[0].AttemptID = "attempt-1"
	run.Nodes[0].Generation = 0
	if _, ok := flowMemoryEvidence(run, run.Nodes[0]); ok {
		t.Fatal("expected node without generation to be skipped")
	}
}
