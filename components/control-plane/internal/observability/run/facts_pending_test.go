package observabilityrun_test

import (
	"errors"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	observabilityruntest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/observabilityruntest"
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	"testing"
	"time"
)

func TestPendingFactsRetryWithoutLeakingOrDroppingConcurrentMetadata(t *testing.T) {
	repo := observabilityruntest.NewMemoryRepository()
	service := observabilityrun.NewService(repo, time.Now)
	sink := &factStub{failure: errors.New("outage")}
	service.Facts = sink
	run, _ := service.Ensure(t.Context(), observabilityrun.EnsureRequest{WorkspaceID: "w", TaskID: "task"})
	fact := observation.Fact{ID: "call", WorkspaceID: "w", ExecutionID: "task", Kind: "usage", At: run.StartedAt}
	if err := service.RecordFacts(t.Context(), "w", "task", []observation.Fact{fact}); err != nil {
		t.Fatal(err)
	}
	if err := service.RecordFacts(t.Context(), "w", "task", []observation.Fact{fact}); err != nil {
		t.Fatal(err)
	}
	if err := service.FlushPendingFacts(t.Context()); err == nil {
		t.Fatal("sink failure hidden from retry worker")
	}
	pending, _ := repo.PendingFacts(t.Context())
	if len(pending) != 1 || len(pending[0].PendingFacts) != 1 {
		t.Fatal(pending)
	}
	if _, err := repo.Upsert(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	sink.failure = nil
	if err := service.WriteFacts(t.Context(), "w", "task", nil); err != nil {
		t.Fatal(err)
	}
	pending, _ = repo.PendingFacts(t.Context())
	if len(pending) != 0 {
		t.Fatal("confirmed outbox not cleared")
	}
	if err := service.RecordFacts(t.Context(), "foreign", "task", []observation.Fact{fact}); !errors.Is(err, observabilityrun.ErrRunNotFound) {
		t.Fatal(err)
	}
	fact.ExecutionID = "foreign"
	if err := service.RecordFacts(t.Context(), "w", "task", []observation.Fact{fact}); !errors.Is(err, observabilityrun.ErrSourceConflict) {
		t.Fatal(err)
	}
	fact.ExecutionID = "task"
	fact.InputTokens = -1
	if err := service.RecordFacts(t.Context(), "w", "task", []observation.Fact{fact}); err == nil {
		t.Fatal("invalid event queued")
	}
}
