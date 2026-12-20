package agentconversation

import (
	"errors"
	"math"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectAnalyticsPrefersTurnTotalsAndSumsDistinctCalls(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	request := sourceEventProject(t, store)
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = insertSourceThread(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Add(-time.Minute)
	finished := start.Add(20 * time.Second)
	secondFinished := start.Add(35 * time.Second)
	first := api.Turn{ID: "first", WorkspaceID: "workspace", ConversationID: "thread", UserID: "owner", Status: "succeeded", ExecutionGeneration: 1, CreatedAt: start, CompletedAt: &finished}
	second := api.Turn{ID: "second", WorkspaceID: "workspace", ConversationID: "thread", UserID: "owner", Status: "succeeded", ExecutionGeneration: 1, CreatedAt: start.Add(25 * time.Second), CompletedAt: &secondFinished}
	for ordinal, turn := range []api.Turn{first, second} {
		if _, err = store.db.ExecContext(t.Context(), `INSERT INTO turns(id,conversation,document,status,ordinal) VALUES(?,?,?,?,?)`, turn.ID, turn.ConversationID, encode(turn), turn.Status, ordinal+1); err != nil {
			t.Fatal(err)
		}
	}
	cost := 0.01
	events := []api.Event{
		{TurnID: first.ID, Sequence: 1, Type: "turn.running", OccurredAt: start.Add(3 * time.Second)},
		{TurnID: first.ID, Sequence: 2, Type: "agent.acp", Data: encode(native.Event{Sequence: 1, Kind: "usage", UsageScope: "model_call", InputTokens: 10, OutputTokens: 4, ReportedCostUSD: &cost}), OccurredAt: start.Add(5 * time.Second)},
		{TurnID: first.ID, Sequence: 3, Type: "agent.acp", Data: encode(native.Event{Sequence: 2, Kind: "usage", UsageScope: "model_call", InputTokens: 10, OutputTokens: 4, ReportedCostUSD: &cost}), OccurredAt: start.Add(6 * time.Second)},
		{TurnID: first.ID, Sequence: 4, Type: "agent.acp", Data: encode(native.Event{Sequence: 3, Kind: "usage", UsageScope: "turn", InputTokens: 11, OutputTokens: 4}), OccurredAt: start.Add(14 * time.Second)},
		{TurnID: first.ID, Sequence: 5, Type: "agent.acp", Data: encode(native.Event{Sequence: 4, Kind: "usage", UsageScope: "turn", InputTokens: 12, OutputTokens: 5}), OccurredAt: start.Add(15 * time.Second)},
		{TurnID: first.ID, Sequence: 6, Type: "agent.acp", Data: encode(native.Event{Sequence: 5, Kind: "completed", InputTokens: 15, OutputTokens: 8}), OccurredAt: finished},
	}
	tx, err = store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if _, err = appendEvent(t.Context(), tx, "thread", event); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	delivery := api.DeliveryRevision{ID: "delivery", Digest: "digest", ThreadID: "thread", TurnID: first.ID, ExecutionGeneration: 1, ExecutionStatus: "succeeded", CreatedAt: start.Add(22 * time.Second)}
	if _, err = store.db.ExecContext(t.Context(), `INSERT INTO project_thread_deliveries(id,thread,document) VALUES(?,?,?)`, delivery.ID, "thread", encode(delivery)); err != nil {
		t.Fatal(err)
	}
	review := api.ThreadReview{DeliveryID: delivery.ID, DeliveryDigest: delivery.Digest, ExecutionGeneration: 1, Status: api.ThreadReviewAccepted}
	if _, err = store.db.ExecContext(t.Context(), `INSERT INTO project_thread_reviews(id,thread,document) VALUES(?,?,?)`, "review", "thread", encode(review)); err != nil {
		t.Fatal(err)
	}
	result, err := store.projectThreadAnalytics(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if result.Tokens.InputTokens != 12 || result.Tokens.OutputTokens != 5 || result.Tokens.Status != "partial" {
		t.Fatalf("tokens=%+v", result.Tokens)
	}
	if result.Cost.KnownAmountUSD == nil || *result.Cost.KnownAmountUSD != 2*cost || result.Cost.Status != "partial" || result.Cost.UnknownSamples != 1 {
		t.Fatalf("cost=%+v", result.Cost)
	}
	if result.AcceptedCost.KnownAmountUSD == nil || *result.AcceptedCost.KnownAmountUSD != 2*cost || result.AcceptedCost.Status != "partial" {
		t.Fatalf("accepted cost=%+v", result.AcceptedCost)
	}
	if result.Cycle.Queued.Milliseconds != 3000 || result.Cycle.Executing.Milliseconds != 17000 || result.Cycle.AwaitingReview.Milliseconds <= 0 {
		t.Fatalf("cycle=%+v", result.Cycle)
	}
	request.Value = encode(map[string]string{"to": start.Add(10 * time.Second).Format(time.RFC3339Nano)})
	beforeTurnTotal, err := store.projectThreadAnalytics(t.Context(), request)
	if err != nil || beforeTurnTotal.Cost.KnownAmountUSD == nil || *beforeTurnTotal.Cost.KnownAmountUSD != 2*cost || beforeTurnTotal.Cost.Status != "complete" || beforeTurnTotal.Tokens.InputTokens != 20 || beforeTurnTotal.Tokens.Status != "complete" {
		t.Fatalf("independent model-call usage=%+v err=%v", beforeTurnTotal, err)
	}
	request.Value = encode(map[string]string{"to": start.Add(21 * time.Second).Format(time.RFC3339Nano)})
	beforeReview, err := store.projectThreadAnalytics(t.Context(), request)
	if err != nil || beforeReview.Cost.KnownAmountUSD == nil || beforeReview.AcceptedCost.KnownAmountUSD != nil {
		t.Fatalf("cost before acceptance=%+v err=%v", beforeReview, err)
	}
	from, to := start.Add(30*time.Second).Format(time.RFC3339Nano), time.Now().UTC().Format(time.RFC3339Nano)
	request.Value = encode(map[string]string{"from": from, "to": to})
	windowed, err := store.projectThreadAnalytics(t.Context(), request)
	if err != nil || windowed.Tokens.InputTokens != 0 || windowed.Cost.KnownAmountUSD != nil {
		t.Fatalf("windowed=%+v err=%v", windowed, err)
	}
	if _, err = store.db.ExecContext(t.Context(), `DELETE FROM project_source_events WHERE project='project' AND json_extract(document,'$.causationId')='review:review'`); err != nil {
		t.Fatal(err)
	}
	request.Value = encode(map[string]string{"to": time.Now().UTC().Add(time.Minute).Format(time.RFC3339Nano)})
	withoutReviewClock, err := store.projectThreadAnalytics(t.Context(), request)
	if err != nil || withoutReviewClock.AcceptedCost.Status != "unknown" || withoutReviewClock.Cycle.AwaitingReview.UnknownIntervals != 1 {
		t.Fatalf("expired review timing=%+v err=%v", withoutReviewClock, err)
	}
}

func TestAnalyticsWindowAndCostRejectUnprovenValues(t *testing.T) {
	t.Parallel()
	for _, input := range [][]byte{[]byte(`{`), encode(map[string]string{"from": "bad"}),
		encode(map[string]string{"from": "2026-01-02T00:00:00Z", "to": "2026-01-01T00:00:00Z"})} {
		if _, err := parseAnalyticsWindow(input); !errors.Is(err, ErrInvalid) {
			t.Fatalf("window %s err=%v", input, err)
		}
	}
	for _, cost := range []*float64{nil, func() *float64 { v := -1.0; return &v }(), func() *float64 { v := math.NaN(); return &v }()} {
		value := api.RuntimeCost{}
		addCostSample(native.Event{ReportedCostUSD: cost}, &value)
		finishCost(&value)
		if value.KnownAmountUSD != nil || value.UnknownSamples != 1 || value.Status != "unknown" {
			t.Fatalf("invalid reported cost=%+v", value)
		}
	}
}

func TestOpenCycleClosesAtHistoricalWindowEnd(t *testing.T) {
	t.Parallel()
	start := time.Now().UTC().Add(-time.Hour)
	end := start.Add(10 * time.Minute)
	total := api.DurationTotal{}
	addDuration(&total, &start, nil, analyticsWindow{to: &end}, time.Now().UTC())
	if total.Milliseconds != 10*time.Minute.Milliseconds() || len(total.OpenSince) != 0 {
		t.Fatalf("historical cycle=%+v", total)
	}
}

func TestQuestionWaitsUseStructuredOrNativeEventsWithoutDoubleCounting(t *testing.T) {
	t.Parallel()
	start := time.Now().UTC().Add(-time.Minute)
	at := func(seconds int) time.Time { return start.Add(time.Duration(seconds) * time.Second) }
	structured := []api.Event{
		{Type: "question.updated", OccurredAt: at(1), Data: encode(map[string]string{"id": "q", "state": "pending"})},
		{Type: "agent.acp", OccurredAt: at(2), Data: encode(map[string]string{"kind": "input_required"})},
		{Type: "question.updated", OccurredAt: at(3), Data: encode(map[string]string{"id": "q", "state": "pending"})},
		{Type: "question.updated", OccurredAt: at(6), Data: encode(map[string]string{"id": "q", "state": "answered"})},
		{Type: "question.updated", OccurredAt: at(7), Data: encode(map[string]string{"id": "open", "state": "pending"})},
		{Type: "question.updated", OccurredAt: at(8), Data: []byte(`{`)},
	}
	end := at(9)
	value := api.DurationTotal{}
	accumulateQuestionWaits(structured, analyticsWindow{to: &end}, at(10), &value)
	if value.Milliseconds != 7*time.Second.Milliseconds() || value.UnknownIntervals != 1 || len(value.OpenSince) != 0 {
		t.Fatalf("structured waits=%+v", value)
	}
	nativeEvents := []api.Event{
		{Type: "agent.acp", OccurredAt: at(1), Data: encode(map[string]string{"kind": "input_required"})},
		{Type: "agent.acp", OccurredAt: at(2), Data: encode(map[string]string{"kind": "question"})},
		{Type: "agent.acp", OccurredAt: at(5), Data: encode(map[string]string{"kind": "permission_resolved"})},
		{Type: "agent.acp", OccurredAt: at(6), Data: []byte(`{`)},
		{Type: "agent.acp", OccurredAt: at(7), Data: encode(map[string]string{"kind": "input_required"})},
	}
	value = api.DurationTotal{}
	accumulateQuestionWaits(nativeEvents, analyticsWindow{}, at(10), &value)
	if value.Milliseconds != 4*time.Second.Milliseconds() || value.UnknownIntervals != 1 || len(value.OpenSince) != 1 || !value.OpenSince[0].Equal(at(7)) {
		t.Fatalf("native waits=%+v", value)
	}
}

func TestDurationRejectsUnknownAndClipsWindow(t *testing.T) {
	t.Parallel()
	start := time.Now().UTC().Add(-time.Hour)
	from, to := start.Add(2*time.Minute), start.Add(8*time.Minute)
	total := api.DurationTotal{}
	addDuration(&total, nil, &to, analyticsWindow{}, time.Now())
	addDuration(&total, &start, &to, analyticsWindow{from: &from, to: &to}, time.Now())
	if total.UnknownIntervals != 1 || total.Milliseconds != 6*time.Minute.Milliseconds() {
		t.Fatalf("clipped duration=%+v", total)
	}
	cycle := api.ProjectCycleMetrics{Blocked: total}
	finishCycle(&cycle)
	if cycle.Blocked.Status != "partial" {
		t.Fatalf("unknown interval status=%+v", cycle.Blocked)
	}
}
