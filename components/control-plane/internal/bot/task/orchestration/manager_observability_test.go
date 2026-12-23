package remotetask

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	observabilityruntest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/observabilityruntest"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

type eventualTelemetryBackend struct {
	calls  atomic.Int32
	report observability.Report
}

func (b *eventualTelemetryBackend) QueryTask(context.Context, observability.TaskQuery) (observability.Report, error) {
	if b.calls.Add(1) == 1 {
		return observability.Report{}, observability.ErrTelemetryNotFound
	}
	return b.report, nil
}
func (*eventualTelemetryBackend) Health(context.Context) observability.BackendHealth {
	return observability.BackendHealth{Name: "greptimedb", Available: true}
}

type missingTelemetryBackend struct{}

func (missingTelemetryBackend) QueryTask(context.Context, observability.TaskQuery) (observability.Report, error) {
	return observability.Report{}, observability.ErrTelemetryNotFound
}

func (missingTelemetryBackend) Health(context.Context) observability.BackendHealth {
	return observability.BackendHealth{Name: "greptimedb", Available: true}
}

type fixedTelemetryBackend struct{ report observability.Report }

func (backend fixedTelemetryBackend) QueryTask(context.Context, observability.TaskQuery) (observability.Report, error) {
	return backend.report, nil
}

func (fixedTelemetryBackend) Health(context.Context) observability.BackendHealth {
	return observability.BackendHealth{Name: "greptimedb", Available: true}
}

func TestObservabilityFallsBackToRunIndexWhenGreptimeHasNoTraceYet(t *testing.T) {
	now := time.Date(2026, time.August, 27, 8, 0, 0, 0, time.UTC)
	repository := observabilityruntest.NewMemoryRepository()
	run, err := repository.Upsert(t.Context(), observabilityrun.Run{
		RunID: "run-1", WorkspaceID: "workspace-1", TaskID: "task-1", Title: "Indexed run",
		FlowID: "flow-1", FlowVersion: "1.0.0", WorkloadKind: "workflow", Status: "running",
		Availability: observabilityrun.AvailabilityDegraded, StartedAt: now, DetailExpiresAt: now.Add(time.Hour), IndexExpiresAt: now.Add(24 * time.Hour),
		Turns: 2, ToolCalls: 3, InputTokens: 10, OutputTokens: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	runs := observabilityrun.NewService(repository, func() time.Time { return now })
	manager := &Manager{observabilityRuns: runs, observabilityBackend: missingTelemetryBackend{}}

	report, err := manager.Observability(t.Context(), run.WorkspaceID, run.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if report.Overview.Availability != observability.AvailabilityPartial || report.Overview.FlowID != run.FlowID || report.Overview.AgentTurns != 2 || report.Overview.Tokens.Total() != 14 || report.Overview.WorkNodes == nil || len(report.Trace.Spans) != 0 {
		t.Fatalf("unexpected index fallback report: %#v", report)
	}
	detail, err := manager.GetObservabilityRun(t.Context(), run.WorkspaceID, run.RunID)
	if err != nil || detail.Error != "" || detail.Report.Overview.Availability != observability.AvailabilityPartial {
		t.Fatalf("unexpected index fallback detail: %#v, %v", detail, err)
	}
}

func TestTerminalAndListDoNotBackfillStatisticsFromTrace(t *testing.T) {
	now := time.Now().UTC()
	runs := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), func() time.Time { return now })
	backend := &eventualTelemetryBackend{}
	manager := &Manager{observabilityRuns: runs, observabilityBackend: backend, now: func() time.Time { return now }}
	record := persistedRecord{TaskID: "task-a", WorkspaceID: "workspace-a"}
	if err := manager.markObservabilityRunTerminal(t.Context(), record, TaskCompleted, now); err != nil {
		t.Fatal(err)
	}
	values, err := manager.ListObservabilityRuns(t.Context(), record.WorkspaceID)
	if err != nil || len(values) != 1 || values[0].Status != "completed" || backend.calls.Load() != 0 {
		t.Fatalf("list triggered Trace statistics backfill: %+v %v calls=%d", values, err, backend.calls.Load())
	}
}

func TestPlanningOnlyTelemetryPreservesRunLifecycleAndRemainsRefreshable(t *testing.T) {
	now := time.Date(2026, time.September, 13, 0, 0, 0, 0, time.UTC)
	ended := now.Add(12 * time.Minute)
	repository := observabilityruntest.NewMemoryRepository()
	run, err := repository.Upsert(t.Context(), observabilityrun.Run{
		RunID: "planning-run", WorkspaceID: "workspace", TaskID: "planning-task", Status: "failed",
		StartedAt: now, EndedAt: &ended, DurationMillis: ended.Sub(now).Milliseconds(),
		Availability: observabilityrun.AvailabilityDegraded, DetailExpiresAt: ended.Add(time.Hour), IndexExpiresAt: ended.Add(24 * time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	report, err := observability.ReportFromStoredSpans(run.TaskID, "greptimedb", []observability.StoredSpan{{
		TraceID: "planning-trace", SpanID: "call", Name: "llm.call", Status: "ok", StartedAt: now.Add(time.Minute), EndedAt: now.Add(2 * time.Minute),
		Attributes: map[string]string{"fusion.worknode.id": "__planning__", "gen_ai.usage.input_tokens": "120", "gen_ai.usage.output_tokens": "30"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	manager := &Manager{observabilityRuns: observabilityrun.NewService(repository, func() time.Time { return ended }), observabilityBackend: fixedTelemetryBackend{report: report}}
	detail, err := manager.GetObservabilityRun(t.Context(), run.WorkspaceID, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Run.Status != "failed" || detail.Run.EndedAt == nil || !detail.Run.EndedAt.Equal(ended) || detail.Run.DurationMillis != run.DurationMillis {
		t.Fatalf("planning spans erased the durable lifecycle: %#v", detail.Run)
	}
	if detail.Report.Overview.Status != "failed" || detail.Report.Overview.DurationMS != run.DurationMillis || !detail.Report.Overview.StartedAt.Equal(now) {
		t.Fatalf("detail lost the indexed lifecycle: %#v", detail.Report.Overview)
	}
	if detail.Run.Availability != observabilityrun.AvailabilityPartial || detail.Run.AggregateVersion != 0 || detail.Run.InputTokens != 0 {
		t.Fatalf("incomplete telemetry was cached as complete: %#v", detail.Run)
	}
	legacy, err := manager.Observability(t.Context(), run.WorkspaceID, run.TaskID)
	if err != nil || legacy.Overview.Status != "failed" || legacy.Trace.Availability != observability.AvailabilityPartial {
		t.Fatalf("legacy detail lost lifecycle: %#v, %v", legacy, err)
	}
	values, err := manager.ListObservabilityRuns(t.Context(), run.WorkspaceID)
	if err != nil || len(values) != 1 || values[0].Status != "failed" || values[0].AggregateVersion != 0 {
		t.Fatalf("list = %#v, %v", values, err)
	}
}
