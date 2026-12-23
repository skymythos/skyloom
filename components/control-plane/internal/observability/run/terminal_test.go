package observabilityrun_test

import (
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	observabilityruntest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/observabilityruntest"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"testing"
	"time"
)

func TestMarkTerminalClosesRunWithoutPretendingTraceIsAvailable(t *testing.T) {
	now := time.Date(2026, time.August, 27, 8, 0, 0, 0, time.UTC)
	service := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), func() time.Time { return now })
	run, err := service.Ensure(t.Context(), observabilityrun.EnsureRequest{WorkspaceID: "workspace-a", TaskID: "task-a", Status: "creating"})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(3 * time.Second)
	terminal, err := service.MarkTerminal(t.Context(), run.WorkspaceID, run.TaskID, "failed", now)
	if err != nil {
		t.Fatal(err)
	}
	if terminal.Status != "failed" || terminal.EndedAt == nil || !terminal.EndedAt.Equal(now) || terminal.DurationMillis != 3000 || terminal.Availability != observabilityrun.AvailabilityDegraded {
		t.Fatalf("terminal run = %#v", terminal)
	}
	// A late duplicate notification cannot rewrite an already durable outcome.
	now = now.Add(time.Minute)
	duplicate, err := service.MarkTerminal(t.Context(), run.WorkspaceID, run.TaskID, "completed", now)
	if err != nil || duplicate.Status != "failed" || duplicate.EndedAt == nil || !duplicate.EndedAt.Equal(terminal.EndedAt.UTC()) {
		t.Fatalf("duplicate terminal update = %#v, %v", duplicate, err)
	}
}

func TestTraceRefreshCannotReplaceCanonicalStatistics(t *testing.T) {
	now := time.Now().UTC()
	service := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), func() time.Time { return now })
	facts := &factStub{values: map[string]observability.FactSummary{"task": {InputTokens: 100, OutputTokens: 40, UnclassifiedTokens: 7, ReasoningTokens: 25, CacheReadTokens: 12, CacheWriteTokens: 3, Calls: 1, UsageKnown: true}}}
	service.Facts = facts
	run, _ := service.Ensure(t.Context(), observabilityrun.EnsureRequest{WorkspaceID: "w", TaskID: "task"})
	updated, err := service.UpdateTrace(t.Context(), "w", run.RunID, observabilityrun.TraceUpdate{TraceID: "trace"})
	if err != nil || updated.InputTokens != 100 || updated.OutputTokens != 40 || updated.UnclassifiedTokens != 7 || updated.ReasoningTokens != 25 || len(facts.writes) != 0 {
		t.Fatalf("trace replaced accounting facts: %+v %v", updated, err)
	}
}

func TestFactsKeepKnownZeroCost(t *testing.T) {
	now := time.Date(2026, time.September, 13, 8, 0, 0, 0, time.UTC)
	service := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), func() time.Time { return now })
	service.Facts = &factStub{values: map[string]observability.FactSummary{"turn-a": {Calls: 1, UsageKnown: true, CostKnown: true, InputTokens: 12, OutputTokens: 4}}}
	run, err := service.Ensure(t.Context(), observabilityrun.EnsureRequest{WorkspaceID: "workspace-a", TaskID: "turn-a"})
	if err != nil {
		t.Fatal(err)
	}
	updated, err := service.Get(t.Context(), run.WorkspaceID, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if !updated.UsageKnown || !updated.CostKnown || updated.EstimatedCostUSD != 0 || updated.InputTokens != 12 || updated.OutputTokens != 4 {
		t.Fatalf("recorded aggregate=%#v", updated)
	}
}
