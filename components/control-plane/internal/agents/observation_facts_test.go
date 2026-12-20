package agentsservice

import (
	"context"
	"encoding/json"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	telemetry "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"testing"
	"time"
)

type factCapture struct{ facts []observation.Fact }

func (s *factCapture) Write(_ context.Context, w, e string, facts []observation.Fact) error {
	for _, f := range facts {
		if err := f.Validate(); err != nil {
			return err
		}
		s.facts = append(s.facts, f)
	}
	return nil
}
func (s *factCapture) Read(context.Context, string, []string) (map[string]telemetry.FactSummary, error) {
	return map[string]telemetry.FactSummary{"legacy": {Calls: 1, InputTokens: 12, CostMicros: 7, ActiveMillis: 65000, CostKnown: true}}, nil
}

func TestAutomationMigrationUsesSavedWorkerTimingAndRetainsUnknownCost(t *testing.T) {
	store := coworkTestStore(t)
	run := createReadModelRun(t, store, automation.Run{ID: "legacy", DefinitionID: "flow"}, 0)
	run.Status = "succeeded"
	run.Nodes = []automation.NodeResult{{ID: "node", Usage: &automation.Usage{InputTokens: 12, CostMicros: 7, CostKnown: false}}}
	run.ActiveMillis = 0
	run.UpdatedAt = time.Now().UTC()
	raw, _ := json.Marshal(run)
	if _, err := store.Pool.Exec(t.Context(), `UPDATE cowork_dag_runs SET body=$1::jsonb WHERE id=$2`, string(raw), run.ID); err != nil {
		t.Fatal(err)
	}
	worker := run
	worker.ActiveMillis = 65000
	projection, _ := json.Marshal(map[string]any{"run": map[string]any{"projection": map[string]any{"run": worker}}})
	if _, err := store.Pool.Exec(t.Context(), `INSERT INTO cowork_run_journals(workspace_id,run_id,execution_generation,runtime_generation,writer_epoch,sequence,record) VALUES('w',$1,1,1,1,1,$2::jsonb)`, run.ID, string(projection)); err != nil {
		t.Fatal(err)
	}
	sink := &factCapture{}
	if err := store.MigrateFacts(t.Context(), sink); err != nil {
		t.Fatal(err)
	}
	var baseline, timing int
	for _, f := range sink.facts {
		switch f.Kind {
		case "baseline_usage":
			baseline++
			if f.InputTokens != 12 || f.CostKnown || f.CostMicros != 7 {
				t.Fatalf("baseline=%+v", f)
			}
		case "timing":
			timing++
			if f.ActiveMillis != 65000 {
				t.Fatalf("timing=%+v", f)
			}
		}
	}
	if baseline != 1 || timing != 1 {
		t.Fatalf("missing legacy evidence %+v", sink.facts)
	}
	service := &Service{Facts: sink}
	page := RunPage{Runs: []RunListItem{{Run: automation.Run{ID: "legacy"}}}}
	if err := service.hydrateRunFacts(t.Context(), "w", &page); err != nil || page.Runs[0].ActiveMillis != 65000 || page.Runs[0].Usage.InputTokens != 12 {
		t.Fatalf("query=%+v %v", page, err)
	}
}

func (s *factCapture) ReadNodes(context.Context, string, string) (map[string]telemetry.FactSummary, error) {
	return map[string]telemetry.FactSummary{"node": {Calls: 1, InputTokens: 12, CostMicros: 7, CostKnown: true}}, nil
}

func TestAutomationDetailUsesCanonicalFactsForRootAndNodes(t *testing.T) {
	run := automation.Run{ID: "legacy", WorkspaceID: "w", Observations: []observation.Fact{{ID: "private-journal"}}, Nodes: []automation.NodeResult{{ID: "node", Usage: &automation.Usage{InputTokens: 9999}}}}
	service := &Service{Store: &memoryStore{run: run}, Facts: &factCapture{}}
	got, err := service.GetRun(t.Context(), principal("workspace_member"), "w", "legacy")
	if err != nil || got.Usage.InputTokens != 12 || got.Nodes[0].Usage.InputTokens != 12 || got.ActiveMillis != 65000 || len(got.Observations) != 0 {
		t.Fatalf("detail contains duplicate/source stats: %+v %v", got, err)
	}
}
