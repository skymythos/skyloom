package agentconversation

import (
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestCallUsagePreservesUnknownCostAndTurnTotalSupersedesCalls(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	sourceEventProject(t, store)
	turn := api.Turn{ID: "call-turn", ConversationID: "thread", WorkspaceID: "workspace", Status: "running"}
	if _, err := store.db.ExecContext(t.Context(), `INSERT INTO turns(id,conversation,document,status,ordinal) VALUES(?,?,?,?,1)`, turn.ID, turn.ConversationID, encode(turn), turn.Status); err != nil {
		t.Fatal(err)
	}
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	known := 0.01
	calls := []native.Event{
		{Sequence: 1, Kind: "usage", UsageScope: "model_call", InputTokens: 7, OutputTokens: 3, ReportedCostUSD: &known},
		{Sequence: 2, Kind: "usage", UsageScope: "model_call", InputTokens: 11, OutputTokens: 5},
	}
	for index, call := range calls {
		if _, err = appendEvent(t.Context(), tx, turn.ConversationID, api.Event{TurnID: turn.ID, Sequence: uint64(index + 1), Type: "agent.acp", Data: encode(call), OccurredAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	cost, tokens := api.RuntimeCost{}, api.ProjectTokenUsage{}
	if err = accumulateTurnUsage(t.Context(), tx, turn, analyticsWindow{}, &cost, &tokens); err != nil {
		t.Fatal(err)
	}
	finishCost(&cost)
	if tokens.InputTokens != 18 || tokens.OutputTokens != 8 || cost.KnownAmountUSD == nil || *cost.KnownAmountUSD != known || cost.KnownSamples != 1 || cost.UnknownSamples != 1 || cost.Status != "partial" {
		t.Fatalf("calls cost=%+v tokens=%+v", cost, tokens)
	}
	total := 0.03
	summary := native.Event{Sequence: 3, Kind: "usage", UsageScope: "turn", InputTokens: 20, OutputTokens: 10, ReportedCostUSD: &total}
	if _, err = appendEvent(t.Context(), tx, turn.ConversationID, api.Event{TurnID: turn.ID, Sequence: 3, Type: "agent.acp", Data: encode(summary), OccurredAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	cost, tokens = api.RuntimeCost{}, api.ProjectTokenUsage{}
	if err = accumulateTurnUsage(t.Context(), tx, turn, analyticsWindow{}, &cost, &tokens); err != nil {
		t.Fatal(err)
	}
	finishCost(&cost)
	if tokens.InputTokens != 20 || tokens.OutputTokens != 10 || cost.KnownAmountUSD == nil || *cost.KnownAmountUSD != total || cost.KnownSamples != 1 || cost.UnknownSamples != 0 || cost.Status != "complete" {
		t.Fatalf("summary double counted cost=%+v tokens=%+v", cost, tokens)
	}
}

func TestCanceledTurnIntersectsWindowUntilNativeStop(t *testing.T) {
	t.Parallel()
	start := time.Now().UTC().Add(-time.Minute)
	canceled, from, stopped := start.Add(5*time.Second), start.Add(10*time.Second), start.Add(15*time.Second)
	turn := api.Turn{Status: "canceled", CreatedAt: start, CompletedAt: &canceled}
	if !turnIntersectsWindow(turn, analyticsWindow{from: &from}) {
		t.Fatal("unconfirmed cancellation disappeared from active window")
	}
	turn.ExecutionStopped, turn.StoppedAt = true, &stopped
	if !turnIntersectsWindow(turn, analyticsWindow{from: &from}) {
		t.Fatal("native cleanup interval disappeared from active window")
	}
	from = stopped.Add(time.Second)
	if turnIntersectsWindow(turn, analyticsWindow{from: &from}) {
		t.Fatal("stopped turn remained in later window")
	}
}
