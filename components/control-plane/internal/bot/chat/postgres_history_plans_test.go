package workspaceagent_test

import (
	"encoding/json"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type hostedHistoryPlan struct {
	NodeType string              `json:"Node Type"`
	Relation string              `json:"Relation Name"`
	Index    string              `json:"Index Name"`
	Rows     float64             `json:"Actual Rows"`
	Loops    float64             `json:"Actual Loops"`
	Filtered float64             `json:"Rows Removed by Filter"`
	Plans    []hostedHistoryPlan `json:"Plans"`
}

func TestPostgresHistoryPlansAvoidReadingUnrelatedBodies(t *testing.T) {
	f := newHostedHistoryFixture(t, 2000)
	_, err := f.repository.PoolForTest().Exec(t.Context(), `INSERT INTO workspace_agent_events(turn_id,sequence,type,payload,occurred_at)
 SELECT $1,100+i,'agent.acp',jsonb_build_object('kind','message','text',repeat('raw-stream-private',1000)),now() FROM generate_series(1,2000) i`, f.accepted.Turn.ID)
	if err != nil {
		t.Fatal(err)
	}
	appendHostedHistoryEvent(t, f, 9999, workspaceagent.EventRuntimeUsage, native.RuntimeUsageEvent{SchemaVersion: 1, EventID: "observed", Kind: native.RuntimeUsageSkillRead, ID: "skill", Name: "Skill"})
	appendHostedHistoryEvent(t, f, 10000, workspaceagent.EventAgentACP, native.Event{Kind: "usage", ContextUsage: &native.ContextUsage{UsedTokens: 42, CapacityTokens: 1000}})
	if _, err = f.repository.PoolForTest().Exec(t.Context(), `ANALYZE workspace_agent_events`); err != nil {
		t.Fatal(err)
	}
	for _, probe := range []struct {
		query string
		args  []any
	}{{workspaceagent.HostedHistoryUsageEventsSQL, []any{f.accepted.Conversation.ID}}, {workspaceagent.HostedHistoryCursorSQL, []any{f.accepted.Conversation.ID}}, {workspaceagent.HostedHistoryContextUsageSQL, []any{f.accepted.Conversation.ID, nil}}} {
		plan := hostedHistoryExplain(t, f, probe.query, probe.args...)
		visits := hostedHistoryRelationVisits(plan, "workspace_agent_events")
		if visits > 20 {
			t.Fatalf("history metadata reread stream bodies: visits=%g plan=%+v", visits, plan)
		}
		t.Logf("events=2003 metadata/cursor/context query event rows visited=%g", visits)
	}
	page := f.page(t, api.HistoryQuery{Limit: 20})
	if len(page.History.PageMessageIDs) != 20 || len(page.HistoryObservations.Events) != 1 {
		t.Fatalf("read amplification rows: messages=%d facts=%d", len(page.Messages), len(page.HistoryObservations.Events))
	}
	t.Logf("2000 historical messages + 2000 stream frames -> ordinary messages=%d compact observations=%d", len(page.History.PageMessageIDs), len(page.HistoryObservations.Events))
}

func hostedHistoryExplain(t *testing.T, f hostedHistoryFixture, query string, args ...any) hostedHistoryPlan {
	t.Helper()
	var raw []byte
	if err := f.repository.PoolForTest().QueryRow(t.Context(), "EXPLAIN (ANALYZE,BUFFERS,FORMAT JSON) "+query, args...).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var results []struct {
		Plan hostedHistoryPlan `json:"Plan"`
	}
	if err := json.Unmarshal(raw, &results); err != nil || len(results) != 1 {
		t.Fatalf("decode query plan: %v", err)
	}
	return results[0].Plan
}

func hostedHistoryRelationVisits(plan hostedHistoryPlan, relation string) float64 {
	visits := float64(0)
	if plan.Relation == relation {
		visits = (plan.Rows + plan.Filtered) * plan.Loops
	}
	for _, child := range plan.Plans {
		visits += hostedHistoryRelationVisits(child, relation)
	}
	return visits
}
