package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/metadata"
)

func observedTurn(t *testing.T, store *Store, id string) api.Acceptance {
	t.Helper()
	value, fresh, err := store.Accept(t.Context(), fixture(id), id)
	if err != nil || !fresh {
		t.Fatalf("accept %s: fresh=%v err=%v", id, fresh, err)
	}
	return value
}

func observation(t *testing.T, store *Store, id string) api.ObservabilitySnapshot {
	t.Helper()
	all, err := store.PendingObservability(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range all {
		if value.TurnID == id {
			return value
		}
	}
	t.Fatalf("missing observation %s among %d", id, len(all))
	return api.ObservabilitySnapshot{}
}

func appendObserved(t *testing.T, store *Store, accepted api.Acceptance, event native.Event) {
	t.Helper()
	if err := store.AppendNative(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, event); err != nil {
		t.Fatal(err)
	}
}

func observedTurnState(t *testing.T, store *Store, accepted api.Acceptance) api.Turn {
	t.Helper()
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	value, err := store.turn(t.Context(), tx, "workspace", accepted.Conversation.ID, accepted.Turn.ID)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestObservabilityProjectsTerminalUsageWithoutCountingCompletedZero(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	accepted := observedTurn(t, store, "observed")
	turnID := accepted.Turn.ID
	queued := observation(t, store, turnID)
	if queued.Status != "queued" || queued.CreatedAt.IsZero() || queued.UsageKnown || queued.CostKnown || !queued.StartedAt.IsZero() {
		t.Fatalf("queued projection: %+v", queued)
	}
	if err := store.Start(t.Context(), "workspace", accepted.Conversation.ID, turnID); err != nil {
		t.Fatal(err)
	}
	cost := 0.01
	appendObserved(t, store, accepted, native.Event{Sequence: 1, Kind: "usage", UsageScope: "model_call", InputTokens: 7, OutputTokens: 3, CacheReadTokens: 2, ReportedCostUSD: &cost})
	appendObserved(t, store, accepted, native.Event{Sequence: 2, Kind: "usage", UsageScope: "model_call", InputTokens: 11, OutputTokens: 5, ReasoningTokens: 2})
	appendObserved(t, store, accepted, native.Event{Sequence: 3, Kind: "tool", ToolID: "tool-1", Status: "in_progress"})
	appendObserved(t, store, accepted, native.Event{Sequence: 4, Kind: "tool", ToolID: "tool-1", Status: "completed"})
	completed := native.Event{Sequence: 5, Kind: "completed", Text: "done"}
	appendObserved(t, store, accepted, completed)
	// 原生重复帧无写入，版本与聚合值必须保持不变。
	finished := observation(t, store, turnID)
	appendObserved(t, store, accepted, completed)
	replayed := observation(t, store, turnID)
	if replayed.Revision != finished.Revision || finished.Status != "succeeded" || finished.StartedAt.IsZero() || finished.EndedAt == nil {
		t.Fatalf("terminal lifecycle: %+v then %+v", finished, replayed)
	}
	if !finished.UsageKnown || finished.CostKnown || finished.InputTokens != 18 || finished.OutputTokens != 10 || finished.CacheReadTokens != 2 || finished.ReasoningTokens != 2 || finished.ToolCalls != 1 || finished.EstimatedCostUSD != cost {
		t.Fatalf("terminal usage: %+v", finished)
	}
	events, err := store.Events(t.Context(), "workspace", accepted.Conversation.ID, 0, 30)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Type != "turn.succeeded" {
			continue
		}
		var data struct {
			UsageKnown bool                                                   `json:"usageKnown"`
			Usage      struct{ InputTokens, OutputTokens, TotalTokens int64 } `json:"usage"`
		}
		if err := json.Unmarshal(event.Data, &data); err != nil || !data.UsageKnown || data.Usage.InputTokens != 18 || data.Usage.OutputTokens != 10 || data.Usage.TotalTokens != 30 {
			t.Fatalf("terminal summary: %+v err=%v", data, err)
		}
		return
	}
	t.Fatal("missing terminal event")
}

func TestObservabilityUnknownUsageAndAckRevisionFence(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	accepted := observedTurn(t, store, "unknown")
	id, conv := accepted.Turn.ID, accepted.Conversation.ID
	first := observation(t, store, id)
	if err := store.AckObservability(t.Context(), "other", conv, id, api.ObservabilityAck{SourceEpoch: first.SourceEpoch, Revision: first.Revision}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong scope: %v", err)
	}
	if err := store.AckObservability(t.Context(), "workspace", conv, id, api.ObservabilityAck{SourceEpoch: "wrong", Revision: first.Revision}); !errors.Is(err, ErrConflict) {
		t.Fatalf("wrong epoch: %v", err)
	}
	if err := store.Start(t.Context(), "workspace", conv, id); err != nil {
		t.Fatal(err)
	}
	appendObserved(t, store, accepted, native.Event{Sequence: 1, Kind: "completed"})
	if err := store.AckObservability(t.Context(), "workspace", conv, id, api.ObservabilityAck{SourceEpoch: first.SourceEpoch, Revision: first.Revision}); err != nil {
		t.Fatal(err)
	}
	latest := observation(t, store, id)
	if latest.Revision <= first.Revision || latest.UsageKnown || latest.CostKnown || latest.InputTokens != 0 || latest.OutputTokens != 0 {
		t.Fatalf("old ack swallowed unknown terminal: %+v", latest)
	}
	events, err := store.Events(t.Context(), "workspace", conv, 0, 20)
	if err != nil {
		t.Fatal(err)
	}
	sawSummary := false
	for _, event := range events {
		if event.Type == "turn.succeeded" {
			sawSummary = true
			var data map[string]any
			if json.Unmarshal(event.Data, &data) != nil || data["usageKnown"] != false || data["usage"] != nil {
				t.Fatalf("unknown terminal summary: %s", event.Data)
			}
		}
	}
	if !sawSummary {
		t.Fatal("missing unknown terminal event")
	}
	if err := store.AckObservability(t.Context(), "workspace", conv, id, api.ObservabilityAck{SourceEpoch: latest.SourceEpoch, Revision: latest.Revision + 1}); !errors.Is(err, ErrConflict) {
		t.Fatalf("future ack: %v", err)
	}
	if err := store.AckObservability(t.Context(), "workspace", conv, id, api.ObservabilityAck{SourceEpoch: latest.SourceEpoch, Revision: latest.Revision}); err != nil {
		t.Fatal(err)
	}
	remaining, err := store.PendingObservability(t.Context())
	if err != nil || len(remaining) != 0 {
		t.Fatalf("acked pending: %d %v", len(remaining), err)
	}
}

func TestObservabilityTurnTotalSupersedesModelCalls(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	accepted := observedTurn(t, store, "turn-total")
	if err := store.Start(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	appendObserved(t, store, accepted, native.Event{Sequence: 1, Kind: "usage", UsageScope: "model_call", InputTokens: 7, OutputTokens: 3})
	appendObserved(t, store, accepted, native.Event{Sequence: 2, Kind: "usage", UsageScope: "model_call", InputTokens: 11, OutputTokens: 5})
	cost := 0.03
	appendObserved(t, store, accepted, native.Event{Sequence: 3, Kind: "usage", UsageScope: "turn", InputTokens: 20, OutputTokens: 10, CacheReadTokens: 3, ReasoningTokens: 2, ReasoningIncludedInOutput: true, ReportedCostUSD: &cost})
	appendObserved(t, store, accepted, native.Event{Sequence: 4, Kind: "completed"})
	value := observation(t, store, accepted.Turn.ID)
	if !value.UsageKnown || !value.CostKnown || value.InputTokens != 20 || value.OutputTokens != 10 || value.CacheReadTokens != 3 || value.ReasoningTokens != 2 || value.EstimatedCostUSD != cost {
		t.Fatalf("turn total double counted: %+v", value)
	}
	events, err := store.Events(t.Context(), "workspace", accepted.Conversation.ID, 0, 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Type == "turn.succeeded" {
			var data struct {
				Usage struct{ TotalTokens int64 } `json:"usage"`
			}
			if err := json.Unmarshal(event.Data, &data); err != nil || data.Usage.TotalTokens != 33 {
				t.Fatalf("turn terminal total: %+v err=%v", data, err)
			}
			return
		}
	}
	t.Fatal("missing terminal total")
}

func TestObservabilityOutboxRestartAndFairness(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	store, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 21 {
		observedTurn(t, store, fmt.Sprintf("fair-%02d", i))
	}
	first, err := store.PendingObservability(t.Context())
	if err != nil || len(first) != 20 {
		t.Fatalf("first batch: %d %v", len(first), err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	second, err := store.PendingObservability(t.Context())
	if err != nil || len(second) != 20 || second[0].TurnID != "fair-20-turn" || second[0].SourceEpoch != first[0].SourceEpoch {
		t.Fatalf("restart/fairness: first=%+v second=%+v err=%v", first[0], second, err)
	}
}

func TestObservabilityBackfillsLegacyTurnReferences(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	store, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	accepted := observedTurn(t, store, "legacy")
	if _, err = store.db.ExecContext(t.Context(), `DROP TRIGGER observability_turn_insert; DROP TRIGGER observability_turn_status; DROP TRIGGER observability_turn_event; DROP TABLE observability_outbox`); err != nil {
		t.Fatal(err)
	}
	epoch := store.sourceEpoch
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	value := observation(t, store, accepted.Turn.ID)
	if value.Revision != 1 || value.SourceEpoch != epoch {
		t.Fatalf("legacy backfill: %+v", value)
	}
}

func TestObservabilityCancelAndRecoveryTransitions(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	queued := observedTurn(t, store, "queued-cancel")
	before := observation(t, store, queued.Turn.ID)
	if _, _, err := store.Cancel(t.Context(), "workspace", queued.Conversation.ID, queued.Turn.ID, queued.Turn.Revision); err != nil {
		t.Fatal(err)
	}
	stopped := observation(t, store, queued.Turn.ID)
	if stopped.Revision <= before.Revision || stopped.Status != "canceled" || stopped.EndedAt == nil || !stopped.StartedAt.IsZero() {
		t.Fatalf("queued cancel: %+v", stopped)
	}
	running := observedTurn(t, store, "running-cancel")
	if err := store.Start(t.Context(), "workspace", running.Conversation.ID, running.Turn.ID); err != nil {
		t.Fatal(err)
	}
	current := observedTurnState(t, store, running)
	if _, _, err := store.Cancel(t.Context(), "workspace", running.Conversation.ID, running.Turn.ID, current.Revision); err != nil {
		t.Fatal(err)
	}
	cancelRequested := observation(t, store, running.Turn.ID)
	if cancelRequested.EndedAt != nil || cancelRequested.StartedAt.IsZero() {
		t.Fatalf("running cancel request: %+v", cancelRequested)
	}
	current = observedTurnState(t, store, running)
	if err := store.recordTurnStopped(t.Context(), current); err != nil {
		t.Fatalf("native stop: %v", err)
	}
	finished := observation(t, store, running.Turn.ID)
	if finished.EndedAt == nil || finished.Revision <= cancelRequested.Revision {
		t.Fatalf("native stopped projection: %+v", finished)
	}
	interrupted := observedTurn(t, store, "recovery")
	if err := store.Start(t.Context(), "workspace", interrupted.Conversation.ID, interrupted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	before = observation(t, store, interrupted.Turn.ID)
	if err := store.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	failed := observation(t, store, interrupted.Turn.ID)
	if failed.Status != "failed" || failed.EndedAt == nil || failed.Revision <= before.Revision {
		t.Fatalf("recover projection: %+v", failed)
	}
}

func TestObservabilityRoleMemberFinalizationTriggersProjection(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	now := time.Now().UTC()
	conversation := fixture("role-observed").Conversation
	conversation.EnvironmentGeneration = 1
	if _, err := store.Prepare(t.Context(), conversation); err != nil {
		t.Fatal(err)
	}
	turn := api.Turn{ID: "role-turn", ConversationID: conversation.ID, WorkspaceID: "workspace", UserID: "owner", MessageID: "role-message", Status: "running", Revision: 1, NextEventSequence: 1, CreatedAt: now, UpdatedAt: now}
	message := api.Message{ID: turn.MessageID, ConversationID: conversation.ID, TurnID: turn.ID, Role: "user", Text: "检查", Action: "role_agent_dispatch", Recipient: &api.MessageAgent{Kind: "role_agent", SessionID: "role-member", AgentAssetID: "agent-a"}, CreatedAt: now}
	if _, err := store.db.ExecContext(t.Context(), `INSERT INTO turns(id,conversation,document,status,ordinal) VALUES(?,?,?,?,1)`, turn.ID, conversation.ID, encode(turn), turn.Status); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(t.Context(), `INSERT INTO messages(id,conversation,document,ordinal) VALUES(?,?,?,1)`, message.ID, conversation.ID, encode(message)); err != nil {
		t.Fatal(err)
	}
	before := observation(t, store, turn.ID)
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	member := encode(map[string]any{"id": "role-member", "conversationId": conversation.ID, "status": "ready", "lastOutput": "完成", "_invocationTurnId": turn.ID, "agent": map[string]string{"assetId": "agent-a"}})
	if done, err := store.finalizeDirectDispatch(t.Context(), tx, member); err != nil || !done {
		t.Fatalf("member finalization: done=%v err=%v", done, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	after := observation(t, store, turn.ID)
	if after.Revision <= before.Revision || after.Status != "succeeded" || after.EndedAt == nil {
		t.Fatalf("member projection: %+v", after)
	}
}

func TestObservabilityTerminalThenDeleteStillProjectsAndAcknowledges(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	accepted := observedTurn(t, store, "deleted-before-poll")
	if err := store.Start(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	appendObserved(t, store, accepted, native.Event{Sequence: 1, Kind: "completed", InputTokens: 4, OutputTokens: 2})
	if err := store.Delete(t.Context(), "workspace", accepted.Conversation.ID); err != nil {
		t.Fatal(err)
	}
	value := observation(t, store, accepted.Turn.ID)
	if value.Status != "succeeded" || !value.SourceDeleted || value.EndedAt == nil || !value.UsageKnown {
		t.Fatalf("deleted terminal projection: %+v", value)
	}
	ack := api.ObservabilityAck{SourceEpoch: value.SourceEpoch, Revision: value.Revision}
	if err := store.AckObservability(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, ack); err != nil {
		t.Fatalf("deleted terminal ack: %v", err)
	}
	if _, err := store.ObservabilityBinding(t.Context(), "wrong", accepted.Conversation.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong workspace binding: %v", err)
	}
	if _, err := store.Locate(t.Context(), accepted.Conversation.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ordinary locate leaked soft deletion: %v", err)
	}
	if err := store.AckObservability(t.Context(), "wrong", accepted.Conversation.ID, accepted.Turn.ID, ack); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong workspace ack: %v", err)
	}
}

func TestObservabilityAcknowledgedTerminalDeletePublishesNewVersion(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	accepted := observedTurn(t, store, "deleted-after-ack")
	if err := store.Start(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	appendObserved(t, store, accepted, native.Event{Sequence: 1, Kind: "completed"})
	before := observation(t, store, accepted.Turn.ID)
	if err := store.AckObservability(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID,
		api.ObservabilityAck{SourceEpoch: before.SourceEpoch, Revision: before.Revision}); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(t.Context(), "workspace", accepted.Conversation.ID); err != nil {
		t.Fatal(err)
	}
	after := observation(t, store, accepted.Turn.ID)
	if after.Revision <= before.Revision || !after.SourceDeleted || after.Status != "succeeded" {
		t.Fatalf("deletion tombstone: before=%+v after=%+v", before, after)
	}
	binding, err := store.ObservabilityBinding(t.Context(), "workspace", accepted.Conversation.ID)
	if err != nil || !binding.Deleted || binding.UserID != "owner" || binding.WorkspaceID != "workspace" || binding.Type != "agent_session" {
		t.Fatalf("deleted binding: %+v err=%v", binding, err)
	}
}

func TestObservabilityBindingRPCExposesDeletedMetadataOnly(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	accepted := observedTurn(t, store, "deleted-binding-rpc")
	if _, _, err := store.Cancel(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, accepted.Turn.Revision); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(t.Context(), "workspace", accepted.Conversation.ID); err != nil {
		t.Fatal(err)
	}
	executor := &blockingExecutor{started: make(chan struct{}), release: make(chan struct{})}
	server, err := NewServer(t.Context(), store, 7, executor)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	response, err := server.Call(ctx, &api.Request{Operation: api.OperationObservabilityBinding, WorkspaceID: "workspace", ConversationID: accepted.Conversation.ID})
	if err != nil || response.Error != "" {
		t.Fatalf("binding rpc: %+v err=%v", response, err)
	}
	var binding api.ObservabilityBinding
	if err := json.Unmarshal(response.Data, &binding); err != nil || !binding.Deleted || binding.ConversationID != accepted.Conversation.ID {
		t.Fatalf("binding payload: %+v err=%v", binding, err)
	}
}
