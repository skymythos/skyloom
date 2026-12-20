package remotetask

import (
	"context"
	"errors"
	runner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runs "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	observabilityruntest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/observabilityruntest"
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	telemetry "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"testing"
	"time"
)

type sandboxFacts struct {
	summary telemetry.FactSummary
	failure error
	written int
}

func (s *sandboxFacts) Read(context.Context, string, []string) (map[string]telemetry.FactSummary, error) {
	return map[string]telemetry.FactSummary{"task": s.summary}, s.failure
}
func (s *sandboxFacts) Write(_ context.Context, _, _ string, facts []observation.Fact) error {
	s.written += len(facts)
	return s.failure
}

type statisticsRunner struct {
	runner.Client
	execution runner.Execution
	failure   error
}

func (r *statisticsRunner) GetExecution(context.Context, runner.ExecutionScope) (runner.Execution, error) {
	return r.execution, r.failure
}

func TestSandboxCannotRetireBeforeCurrentGenerationStatisticsAreConfirmed(t *testing.T) {
	sink := &sandboxFacts{}
	service := runs.NewService(observabilityruntest.NewMemoryRepository(), time.Now)
	service.Facts = sink
	handle := sandbox.Handle{ID: "sandbox", TaskID: "task"}
	source := &statisticsRunner{execution: runner.Execution{Status: runner.ExecutionCompleted, ExecutionGeneration: 2}}
	manager := &Manager{observabilityRuns: service, routes: map[string]*route{"task": {workspaceID: "w", sandbox: handle, runner: source, last: TaskSnapshot{Status: TaskCompleted, ExecutionGeneration: 2}}}}
	sink.summary = telemetry.FactSummary{Complete: true, Generation: 1}
	if err := manager.flushSandboxFacts(t.Context(), handle); err == nil {
		t.Fatal("old generation allowed source deletion")
	}
	source.execution.ObservationFacts = []observation.Fact{telemetry.TimingFact("w", "task", "final", time.Now(), 12, true, 2, 7)}
	sink.failure = errors.New("sink unavailable")
	if err := manager.flushSandboxFacts(t.Context(), handle); err == nil {
		t.Fatal("unavailable sink allowed source deletion")
	}
	sink.failure = nil
	if err := manager.flushSandboxFacts(t.Context(), handle); err != nil || sink.written != 1 {
		t.Fatalf("export=%d %v", sink.written, err)
	}
	sink.summary = telemetry.FactSummary{Complete: true, Generation: 2}
	source.failure = errors.New("source already gone")
	if err := manager.flushSandboxFacts(t.Context(), handle); err != nil {
		t.Fatal("confirmed data still depended on sandbox", err)
	}
	if !manager.syncObservationFacts(t.Context(), "w", "task", nil) {
		t.Fatal("healthy sink rejected")
	}
	manager.routes["task"].lost = true
	if err := manager.flushSandboxFacts(t.Context(), handle); err != nil {
		t.Fatal(err)
	}
}
