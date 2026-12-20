package agentsservice

import (
	"encoding/json"
	"testing"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestPostgresRunListDoesNotCalculateStatistics(t *testing.T) {
	store := coworkTestStore(t)
	known := &automation.Usage{InputTokens: 10, OutputTokens: 5, CostMicros: 500000, CostKnown: true}
	unknown := &automation.Usage{InputTokens: 4, OutputTokens: 2, CostMicros: 200000, CostKnown: false}
	for _, tc := range []struct {
		name  string
		nodes []automation.NodeResult
	}{
		{name: "missing"},
		{name: "zero", nodes: []automation.NodeResult{{Usage: &automation.Usage{CostKnown: true}}}},
		{name: "nodes", nodes: []automation.NodeResult{{Usage: known}, {}, {Usage: known}}},
		{name: "partial", nodes: []automation.NodeResult{{Usage: known}, {Usage: unknown}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := createReadModelRun(t, store, automation.Run{ID: tc.name, DefinitionID: "flow"}, 0)
			run.Nodes, run.ActiveMillis = tc.nodes, 65000
			raw, err := json.Marshal(run)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = store.Pool.Exec(t.Context(), `UPDATE cowork_dag_runs SET body=$1::jsonb WHERE id=$2`, string(raw), run.ID); err != nil {
				t.Fatal(err)
			}
			page, err := store.ListRuns(t.Context(), RunQuery{WorkspaceID: "w", Limit: MaxRunPage})
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range page.Runs {
				if item.ID != run.ID {
					continue
				}
				if item.Usage != nil || item.ActiveMillis != 0 || len(item.Nodes) != 0 || len(item.Inputs) != 0 {
					t.Fatalf("list metrics = %+v, want usage %+v and duration %d", item, run.TotalUsage(), run.ActiveMillis)
				}
				return
			}
			t.Fatal("run missing from list")
		})
	}
}
