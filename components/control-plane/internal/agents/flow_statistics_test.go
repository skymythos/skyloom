package agentsservice

import (
	"context"
	"errors"
	"testing"
	"time"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

type flowCostCapture struct {
	factCapture
	values        map[string]observability.FlowCosts
	reads, writes int
	err           error
}

func (s *flowCostCapture) EnsureFlowFacts(context.Context) error { return s.err }
func (s *flowCostCapture) WriteFlowExecution(context.Context, string, string, string, time.Time) error {
	s.writes++
	return s.err
}
func (s *flowCostCapture) ReadFlowCosts(context.Context, string) (map[string]observability.FlowCosts, error) {
	s.reads++
	return s.values, s.err
}

func TestFlowCostsReadOnceAndRetainIncompleteSubtotal(t *testing.T) {
	rows := []FlowOverview{
		{ID: "complete", Statistics: FlowStatistics{TotalRuns: 2}},
		{ID: "expired", Statistics: FlowStatistics{TotalRuns: 3}},
		{ID: "unknown", Statistics: FlowStatistics{TotalRuns: 1}},
		{ID: "idle"},
	}
	facts := &flowCostCapture{values: map[string]observability.FlowCosts{
		"complete": {Runs: 2, CostMicros: 12}, "expired": {Runs: 2, CostMicros: 9}, "unknown": {Runs: 1, CostMicros: 7, UnknownRuns: 1},
	}}
	service := Service{Lifecycle: &overviewLifecycle{overviews: rows}, Facts: facts}
	got, err := service.ListFlowOverviews(t.Context(), principal("workspace_member"), "w")
	if err != nil || facts.reads != 1 || !got[0].Statistics.CostKnown || got[0].Statistics.CostMicros != 12 || !got[3].Statistics.CostKnown {
		t.Fatalf("batch costs: %+v %v, reads=%d", got, err, facts.reads)
	}
	if got[1].Statistics.CostKnown || got[1].Statistics.CostMicros != 9 || got[2].Statistics.CostKnown || got[2].Statistics.CostMicros != 7 {
		t.Fatalf("unknown costs reported as complete: %+v", got)
	}
	facts.err = errors.New("database unavailable")
	if _, err := service.ListFlowOverviews(t.Context(), principal("workspace_member"), "w"); !errors.Is(err, facts.err) {
		t.Fatalf("database failure hidden: %v", err)
	}
	before := facts.reads
	if _, err := service.ListFlowOverviews(t.Context(), principal("workspace_member"), "other"); !errors.Is(err, ErrForbidden) || facts.reads != before {
		t.Fatalf("unauthorized statistics read: %v", err)
	}
}

func TestFlowIndexExcludesTrialsAndMustBeAcknowledgedBeforeUsage(t *testing.T) {
	facts := &flowCostCapture{}
	service := Service{Facts: facts}
	run := automation.Run{ID: "run", WorkspaceID: "w", DefinitionID: "flow", Trial: true}
	if err := service.writeObservationFacts(t.Context(), run); err != nil || facts.writes != 0 {
		t.Fatalf("trial indexed: %v", err)
	}
	run.Trial = false
	facts.err = errors.New("index unavailable")
	if err := service.writeObservationFacts(t.Context(), run); !errors.Is(err, facts.err) || facts.writes != 1 || len(facts.facts) != 0 {
		t.Fatalf("index failure acknowledged: %v, %+v", err, facts)
	}
}

func TestFlowIndexMigrationBackfillsOnlyFormalRuns(t *testing.T) {
	store := coworkTestStore(t)
	createReadModelRun(t, store, automation.Run{ID: "formal", DefinitionID: "flow"}, 0)
	createReadModelRun(t, store, automation.Run{ID: "trial", DefinitionID: "flow", Trial: true}, 0)
	facts := &flowCostCapture{}
	if err := store.MigrateFacts(t.Context(), facts); err != nil || facts.writes != 1 {
		t.Fatalf("backfill: writes=%d err=%v", facts.writes, err)
	}
}
