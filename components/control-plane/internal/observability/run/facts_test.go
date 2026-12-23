package observabilityrun_test

import (
	"context"
	"errors"
	"testing"
	"time"

	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	observabilityruntest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/observabilityruntest"
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

type factStub struct {
	values  map[string]observability.FactSummary
	writes  []observation.Fact
	failure error
}

func (s *factStub) Write(_ context.Context, _, _ string, facts []observation.Fact) error {
	s.writes = append(s.writes, facts...)
	return s.failure
}
func (s *factStub) Read(_ context.Context, _ string, ids []string) (map[string]observability.FactSummary, error) {
	result := map[string]observability.FactSummary{}
	for _, id := range ids {
		if value, ok := s.values[id]; ok {
			result[id] = value
		}
	}
	return result, s.failure
}

func TestStatisticsFailureDoesNotAcknowledgeSource(t *testing.T) {
	service := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), time.Now)
	service.Facts = &factStub{failure: errors.New("storage unavailable")}
	source := snapshotFixture()
	if _, err := service.ApplySourceSnapshot(t.Context(), "owner", source); err == nil {
		t.Fatal("failed statistics write was acknowledged")
	}
}

func TestListStatisticsComeFromFactsInsteadOfIndex(t *testing.T) {
	now := time.Now().UTC()
	repository := observabilityruntest.NewMemoryRepository()
	service := observabilityrun.NewService(repository, func() time.Time { return now })
	run, _ := service.Ensure(t.Context(), observabilityrun.EnsureRequest{WorkspaceID: "w", TaskID: "task"})
	run.InputTokens, run.EstimatedCostUSD = 9999, 9999
	_, _ = repository.Upsert(t.Context(), run)
	service.Facts = &factStub{values: map[string]observability.FactSummary{"task": {InputTokens: 12, OutputTokens: 3, CostMicros: 500000, Calls: 1, UsageKnown: true, CostKnown: true, ActiveMillis: 2500}}}
	page, err := service.Query(t.Context(), observabilityrun.Query{WorkspaceID: "w", From: now.Add(-time.Hour), To: now.Add(time.Hour), Limit: 10})
	if err != nil || len(page.Items) != 1 || page.Items[0].InputTokens != 12 || page.Items[0].EstimatedCostUSD != .5 || page.Items[0].DurationMillis != 2500 {
		t.Fatalf("query used stale index: %+v %v", page, err)
	}
}

func TestNewExecutionGenerationDoesNotReuseOldCompleteness(t *testing.T) {
	repository := observabilityruntest.NewMemoryRepository()
	service := observabilityrun.NewService(repository, time.Now)
	run, _ := service.Ensure(t.Context(), observabilityrun.EnsureRequest{WorkspaceID: "w", TaskID: "task"})
	service.Facts = &factStub{values: map[string]observability.FactSummary{"task": {Calls: 1, InputTokens: 10, CostMicros: 5, CostKnown: true, UsageKnown: true, Complete: true, Generation: 1}}}
	if err := service.ObserveExecution(t.Context(), "w", "task", "failed", 1); err != nil {
		t.Fatal(err)
	}
	if err := service.ObserveExecution(t.Context(), "w", "task", "running", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Upsert(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	value, err := service.Get(t.Context(), "w", run.RunID)
	if err != nil || value.Status != "running" || value.EndedAt != nil || value.CostKnown || value.UsageKnown || value.InputTokens != 10 || value.EstimatedCostUSD != .000005 {
		t.Fatalf("old generation masked active retry: %+v %v", value, err)
	}
}

type modelFactStub struct {
	factStub
	models map[string][]observability.ModelFacts
}

func (s *modelFactStub) ReadModels(context.Context, string, []string) (map[string][]observability.ModelFacts, error) {
	return s.models, nil
}

func TestMixedRunGroupsCostsByActualModels(t *testing.T) {
	now := time.Now().UTC()
	service := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), func() time.Time { return now })
	_, _ = service.Ensure(t.Context(), observabilityrun.EnsureRequest{WorkspaceID: "w", TaskID: "mixed", ModelID: "root-binding"})
	service.Facts = &modelFactStub{factStub: factStub{values: map[string]observability.FactSummary{"mixed": {Calls: 2, InputTokens: 30, CostMicros: 500000, CostKnown: true, UsageKnown: true}}}, models: map[string][]observability.ModelFacts{"mixed": {{ModelID: "a", Summary: observability.FactSummary{Calls: 1, InputTokens: 12, CostMicros: 200000, CostKnown: true}}, {ModelID: "b", Summary: observability.FactSummary{Calls: 1, InputTokens: 18, CostMicros: 300000, CostKnown: true}}}}}
	report, err := service.Workspace(t.Context(), observabilityrun.Query{WorkspaceID: "w", From: now.Add(-time.Hour), To: now.Add(time.Hour)}, time.UTC, time.Hour)
	if err != nil || len(report.Models) != 2 || report.Models[0].ModelID != "b" || report.Models[0].Summary.InputTokens != 18 || report.Summary.EstimatedCostUSD != .5 {
		t.Fatalf("mixed attribution=%+v %v", report, err)
	}
}

func TestWorkspaceRetainsConfirmedAmountsWhenFailureLeavesUnknownTail(t *testing.T) {
	var summary observabilityrun.Summary
	observabilityrun.AddSummary(&summary, observabilityrun.Run{Status: "failed", InputTokens: 12, EstimatedCostUSD: .2, ToolCalls: 2})
	if summary.InputTokens != 12 || summary.EstimatedCostUSD != .2 || summary.ToolCalls != 2 || summary.UnknownUsageRuns != 1 || summary.UnknownCostRuns != 1 || summary.KnownCostRuns != 0 {
		t.Fatalf("confirmed lower bound disappeared: %+v", summary)
	}
}

func TestLegacyMigrationRetainsCountersAndUnknownDuration(t *testing.T) {
	at := time.Now().UTC()
	end := at.Add(time.Minute)
	facts := observabilityrun.LegacyFacts(observabilityrun.Run{WorkspaceID: "w", TaskID: "legacy", StartedAt: at, EndedAt: &end, Status: "failed", InputTokens: 12, UsageKnown: true, ToolCalls: 2, Turns: 3})
	counters := map[string]int64{}
	for _, f := range facts {
		if err := f.Validate(); err != nil {
			t.Fatal(err)
		}
		counters[f.Kind] += f.Quantity
		if f.Kind == "seal" && (f.UsageKnown || f.CostKnown) {
			t.Fatal("failed history falsely complete")
		}
	}
	if counters["legacy_tool"] != 2 || counters["legacy_turn"] != 3 || len(facts) != 4 {
		t.Fatalf("legacy metadata lost: %+v", facts)
	}
}

func TestAnalyticsDoNotReplaceUnavailableFactsWithZero(t *testing.T) {
	now := time.Now().UTC()
	service := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), func() time.Time { return now })
	run, _ := service.Ensure(t.Context(), observabilityrun.EnsureRequest{WorkspaceID: "w", TaskID: "task", OwnerUserID: "owner", WorkloadKind: "assistant", WorkloadID: "conversation"})
	unavailable := errors.New("statistics unavailable")
	service.Facts = &factStub{failure: unavailable}
	if _, err := service.Get(t.Context(), "w", run.RunID); !errors.Is(err, unavailable) {
		t.Fatal(err)
	}
	if _, err := service.GetByTask(t.Context(), "w", "task"); !errors.Is(err, unavailable) {
		t.Fatal(err)
	}
	query := observabilityrun.Query{WorkspaceID: "w", OwnerUserID: "owner", From: now.Add(-time.Hour), To: now.Add(time.Hour)}
	if _, err := service.Query(t.Context(), query); !errors.Is(err, unavailable) {
		t.Fatal(err)
	}
	if _, err := service.Workspace(t.Context(), query, time.UTC, time.Hour); !errors.Is(err, unavailable) {
		t.Fatal(err)
	}
	if _, err := service.Sessions(t.Context(), query); !errors.Is(err, unavailable) {
		t.Fatal(err)
	}
}
