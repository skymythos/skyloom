package botchannel

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestPostgresAssistantRetryVersionOutrunsUncommittedProgress(t *testing.T) {
	ctx, store := postgresTestStore(t)
	event := testEvent("retry-input", "retry-chat", "sender")
	if err := store.Enqueue(ctx, event); err != nil {
		t.Fatal(err)
	}
	job, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "crashed-worker", time.Now().Add(time.Second), time.Minute)
	if err != nil || job == nil {
		t.Fatalf("job=%#v %v", job, err)
	}
	_, backend, sender := newEngineFakes()
	engine, err := NewEngine(store, backend, sender, event.Provider, event.TenantID, "recovered-worker", "")
	if err != nil {
		t.Fatal(err)
	}
	reply := engine.reply(*job, nil, "崩溃前较多增量")
	reply.Streaming = true
	reply.View = &imgateway.ConversationView{Assistant: &imgateway.AssistantTurnView{TurnID: stableID("input", job.ID), Version: 19, State: "running"}}
	if err := store.PublishProgress(ctx, *job, *reply); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE lark_bot_jobs SET lease_until=$2 WHERE id=$1`, job.ID, time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	backend.processFn = func(_ context.Context, _ Actor, session Session, input Input) (Result, error) {
		if input.AssistantVersion < 20 {
			t.Fatalf("recovered version=%d", input.AssistantVersion)
		}
		turn := &AssistantTurn{ID: input.IdempotencyKey, Version: input.AssistantVersion + 1, State: "completed", ReplyID: input.ReplyID, Text: "少量增量后的正确终态"}
		session.AssistantTurn = turn
		return Result{Session: session, ReplyID: turn.ReplyID, Text: turn.Text, Assistant: turn.View()}, nil
	}
	if _, err := engine.StepJob(ctx); err != nil {
		t.Fatal(err)
	}
	final, err := store.FindReply(ctx, reply.ID)
	if err != nil || final.Text != "少量增量后的正确终态" || final.Streaming || final.View.Assistant.Version <= 19 {
		t.Fatalf("final=%#v %v", final, err)
	}
}

func TestPostgresAssistantPendingRecoveryKeepsReplyIdentityAndVersion(t *testing.T) {
	ctx, store := postgresTestStore(t)
	event := testEvent("assistant-inbound", "assistant-chat", "sender")
	if err := store.Enqueue(ctx, event); err != nil {
		t.Fatal(err)
	}
	job, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "worker", time.Now().Add(time.Second), time.Minute)
	if err != nil || job == nil {
		t.Fatalf("job=%#v %v", job, err)
	}
	turn := &AssistantTurn{ID: "turn", Version: 1, State: "running", ReplyID: "answer", RequestID: "stable-request", OriginalText: "更新对象", Pending: &AssistantPreparedOperation{ID: "proposal", OperationID: "update", Query: json.RawMessage(`{"id":"object"}`), Body: json.RawMessage(`{"enabled":true}`), ExpiresAt: time.Now().Add(time.Minute)}}
	session := Session{Provider: event.Provider, TenantID: event.TenantID, ChatID: event.ChatID, ScopeID: job.ReplyTo, UserID: "user", Mode: "assistant", AssistantTurn: turn}
	reply := Reply{ID: turn.ReplyID, Event: event, Session: &session, Text: "正在处理", Streaming: true, View: &imgateway.ConversationView{Assistant: turn.View()}}
	if err := store.PublishProgress(ctx, *job, reply); err != nil {
		t.Fatal(err)
	}
	turn.Version, turn.State = 2, "confirmation_required"
	reply.Streaming, reply.Text, reply.View = false, "请确认", &imgateway.ConversationView{Assistant: turn.View()}
	if err := store.FinishJob(ctx, *job, &session, nil, &reply, nil); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadSession(ctx, session)
	if err != nil || loaded.AssistantTurn.Pending.OperationID != "update" || !jsonEquivalent(loaded.AssistantTurn.Pending.Body, []byte(`{"enabled":true}`)) {
		t.Fatalf("loaded=%#v %v", loaded, err)
	}
	claimed, err := store.ClaimReply(ctx, event.Provider, event.TenantID, "deliver", time.Now().Add(time.Second), time.Minute)
	if err != nil || claimed == nil {
		t.Fatalf("reply=%#v %v", claimed, err)
	}
	wire := claimed.GatewayReply()
	wire.ExternalMessageID = "external-message"
	if err := store.SaveReplyDelivery(ctx, wire, []byte(`{"cardId":"card","messageId":"external-message","sequence":7}`)); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishReply(ctx, *claimed); err != nil {
		t.Fatal(err)
	}
	input := Input{IdempotencyKey: turn.ID, ReplyID: turn.ReplyID}
	engine := &Engine{store: store}
	if err := engine.seedAssistantVersion(ctx, &input); err != nil || input.AssistantVersion != 3 {
		t.Fatalf("recovery version=%d %v", input.AssistantVersion, err)
	}
	continueAssistantReply(t, store, loaded, reply, event)
}

func continueAssistantReply(t *testing.T, store *PostgresStore, session Session, reply Reply, event Event) {
	t.Helper()
	ctx := t.Context()
	event.EventID = "confirmation-job"
	if err := store.Enqueue(ctx, event); err != nil {
		t.Fatal(err)
	}
	job, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "restarted", time.Now().Add(time.Second), time.Minute)
	if err != nil || job == nil {
		t.Fatalf("job=%#v %v", job, err)
	}
	session.AssistantTurn.Version, session.AssistantTurn.State = 3, "running"
	reply.Session = &session
	reply.Streaming, reply.Text, reply.View = true, "正在续答", &imgateway.ConversationView{Assistant: session.AssistantTurn.View()}
	if err := store.PublishProgress(ctx, *job, reply); err != nil {
		t.Fatal(err)
	}
	session.AssistantTurn.Version, session.AssistantTurn.State = 4, "completed"
	reply.Streaming, reply.Text, reply.View = false, "已更新", &imgateway.ConversationView{Assistant: session.AssistantTurn.View()}
	if err := store.FinishJob(ctx, *job, &session, nil, &reply, nil); err != nil {
		t.Fatal(err)
	}
	if err := store.PublishProgress(ctx, *job, reply); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale publisher=%v", err)
	}
	final, err := store.FindReply(ctx, reply.ID)
	if err != nil || final.ExternalMessageID != "external-message" || final.View.Assistant.Version != 4 || final.Streaming {
		t.Fatalf("final=%#v %v", final, err)
	}
	var delivery map[string]any
	if json.Unmarshal(final.Delivery, &delivery) != nil || delivery["cardId"] != "card" {
		t.Fatalf("delivery=%s", final.Delivery)
	}
}

type expiringAssistantBackend struct{ *engineBackend }

func (backend *expiringAssistantBackend) AdvanceOperation(context.Context, Actor, Session, Execution) (Result, error) {
	return Result{}, errors.New("report failed")
}

func (backend *expiringAssistantBackend) AdvanceOperationProgress(ctx context.Context, _ Actor, session Session, _ Execution, input Input) (Result, error) {
	view := session.AssistantTurn.View()
	view.State, view.Version = "running", 100
	if err := input.ProgressSnapshot(ctx, "超时前的多次进度", PlatformAuthority{}, view); err != nil {
		return Result{}, err
	}
	return Result{}, errors.New("report failed after progress")
}

func (backend *expiringAssistantBackend) AbandonOperation(session Session, _ Execution) Result {
	session.AssistantTurn = session.AssistantTurn.Clone()
	session.AssistantTurn.Version++
	session.AssistantTurn.State, session.AssistantTurn.Text = "unknown", "报告已停止，请查询实际业务状态。"
	turn := session.AssistantTurn
	return Result{Session: session, ReplyID: turn.ReplyID, Assistant: turn.View(), Text: turn.Text}
}

func (backend *expiringAssistantBackend) ExpireOperation(session Session, operation Execution) (Result, bool) {
	return backend.AbandonOperation(session, operation), true
}

func TestPostgresAssistantExpiredReportFinalOutrunsFailedProgress(t *testing.T) {
	ctx, store := postgresTestStore(t)
	event := testEvent("expired-report-input", "expired-report-chat", "sender")
	if err := store.Enqueue(ctx, event); err != nil {
		t.Fatal(err)
	}
	job, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "worker", time.Now().Add(time.Second), time.Minute)
	if err != nil || job == nil {
		t.Fatalf("job=%#v %v", job, err)
	}
	turn := &AssistantTurn{ID: "turn", RequestID: "turn", Version: 5, State: "reporting", ReplyID: "expired-answer"}
	session := Session{Provider: event.Provider, TenantID: event.TenantID, ChatID: event.ChatID, ScopeID: job.ReplyTo, UserID: "user", Mode: "assistant", AssistantTurn: turn}
	reply := Reply{ID: turn.ReplyID, Event: event, Session: &session, Text: "正在读取结果", View: &imgateway.ConversationView{Assistant: turn.View()}}
	followup := &Job{ID: "expired-report-job", Event: event, Snapshot: &session, ReplyTo: job.ReplyTo, Execution: &Execution{Kind: AssistantReportOperation, ID: turn.ID, Operation: true, StartedAt: time.Now().Add(-4 * time.Minute)}}
	if err := store.FinishJob(ctx, *job, &session, nil, &reply, followup); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE lark_bot_jobs SET available_at=$2 WHERE id=$1`, followup.ID, time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	_, base, sender := newEngineFakes()
	engine, err := NewEngine(store, &expiringAssistantBackend{base}, sender, event.Provider, event.TenantID, "report-worker", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.StepJob(ctx); err != nil {
		t.Fatal(err)
	}
	final, err := store.FindReply(ctx, turn.ReplyID)
	if err != nil || final.Streaming || final.View.Assistant.State != "unknown" || final.View.Assistant.Version <= 100 {
		t.Fatalf("final=%#v %v", final, err)
	}
	loaded, err := store.LoadSession(ctx, session)
	if err != nil || loaded.AssistantTurn.Version != final.View.Assistant.Version {
		t.Fatalf("session=%#v %v", loaded, err)
	}
}
