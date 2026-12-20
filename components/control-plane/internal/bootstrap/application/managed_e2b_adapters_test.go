package application

import (
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	observabilityruntest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/observabilityruntest"
)

func TestManagedObservabilityAdapterMapsManagedAgentSessionAndProgress(t *testing.T) {
	t.Parallel()

	svc := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), nil)
	adapter := newManagedObservabilityAdapter(svc)
	if adapter == nil {
		t.Fatal("expected non-nil adapter")
	}

	err := adapter.EnsureRun(t.Context(), managed.ObservabilityStart{
		WorkspaceID: "ws-1",
		RunID:       "mrun-1",
		Domain:      managed.DomainSession,
		Title:       "排查 502 告警",
		AgentID:     "ma-ops",
		AgentName:   "运维助手",
		ModelID:     "claude-sonnet-4",
	})
	if err != nil {
		t.Fatalf("EnsureRun: %v", err)
	}

	run, err := svc.GetByTask(t.Context(), "ws-1", "mrun-1")
	if err != nil {
		t.Fatalf("GetByTask: %v", err)
	}
	if run.WorkloadKind != observabilityrun.WorkloadKindManagedAgent || run.WorkloadID != "ma-ops" || run.FlowID != "ma-ops" || run.Title != "排查 502 告警" {
		t.Fatalf("unexpected run identity = %+v", run)
	}

	if err := adapter.RecordProgress(t.Context(), managed.ObservabilityProgress{
		WorkspaceID: "ws-1", RunID: "mrun-1", TraceID: "abcdef0123456789abcdef0123456789",
		InputTokens: 500, OutputTokens: 120, CacheReadTokens: 800, CacheWriteTokens: 50,
		Turns: 1, ActiveElapsedMs: 1200,
	}); err != nil {
		t.Fatalf("RecordProgress: %v", err)
	}

	if err := adapter.FinishRun(t.Context(), managed.ObservabilityFinish{
		WorkspaceID: "ws-1", RunID: "mrun-1", Status: "completed", TraceID: "abcdef0123456789abcdef0123456789",
		InputTokens: 900, OutputTokens: 260, CacheReadTokens: 1200, CacheWriteTokens: 50,
		Turns: 2, ActiveElapsedMs: 2400, EndedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("FinishRun: %v", err)
	}

	finalRun, err := svc.GetByTask(t.Context(), "ws-1", "mrun-1")
	if err != nil {
		t.Fatalf("GetByTask final: %v", err)
	}
	if finalRun.Status != "completed" || finalRun.InputTokens != 900 || finalRun.CacheReadTokens != 1200 || finalRun.Turns != 2 || !finalRun.UsageKnown {
		t.Fatalf("unexpected final run = %+v", finalRun)
	}
}
