package botchannel

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestPostgresMultiAgentDispatchSurvivesJobAndPollReload(t *testing.T) {
	ctx, store := postgresTestStore(t)
	event := testEvent("multi-agent", "multi-agent-chat", "sender")
	event.ControlAction = &imgateway.CardAction{Action: "control_agent_dispatch", ReplyID: "control", Control: &imgateway.ControlAction{Revision: 1, Values: []string{"a", "b"}, Text: "检查设计"}}
	if err := store.Enqueue(ctx, event); err != nil {
		t.Fatal(err)
	}
	job, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "worker", time.Now().Add(time.Second), time.Minute)
	if err != nil || job == nil {
		t.Fatalf("job=%#v err=%v", job, err)
	}
	if !reflect.DeepEqual(job.Event.ControlAction.Control.Values, []string{"a", "b"}) {
		t.Fatal("持久队列丢失多选")
	}
	execution := &Execution{Kind: "workspace-turn-group", ID: "group", WorkspaceID: "workspace", ConversationID: "conversation", Notice: "成员 C 未受理", Members: []Execution{
		{Kind: "workspace-turn", ID: "turn-a", Name: "架构师", WorkspaceID: "workspace", ConversationID: "conversation"},
		{Kind: "workspace-turn", ID: "turn-b", Name: "审查员", WorkspaceID: "workspace", ConversationID: "conversation"},
	}}
	session := Session{Provider: event.Provider, TenantID: event.TenantID, ChatID: event.ChatID, ScopeID: job.ReplyTo, UserID: "user", Mode: "fusion-bot", WorkspaceID: "workspace", ConversationID: "conversation", LastExecution: execution}
	poll := &Job{ID: "group-poll", Event: event, Snapshot: &session, Execution: execution, ReplyTo: job.ReplyTo}
	if err := store.FinishJob(ctx, *job, &session, nil, nil, poll); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadSession(ctx, session)
	if err != nil || !reflect.DeepEqual(loaded.LastExecution, execution) {
		t.Fatalf("session=%#v err=%v", loaded.LastExecution, err)
	}
	recovered, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "restarted-worker", time.Now().Add(time.Minute), time.Minute)
	if err != nil || recovered == nil || !reflect.DeepEqual(recovered.Execution, execution) {
		t.Fatalf("poll=%#v err=%v", recovered, err)
	}
}

func TestPostgresUncertainDispatchKeepsRecoveryAndInputOrder(t *testing.T) {
	ctx, store := postgresTestStore(t)
	event := testEvent("dispatch-recovery", "dispatch-recovery-chat", "sender")
	event.ControlAction = &imgateway.CardAction{Action: "control_agent_dispatch", ReplyID: "control", Control: &imgateway.ControlAction{Revision: 1, Values: []string{"a", "b"}, Text: "检查设计"}}
	if err := store.Enqueue(ctx, event); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(time.Second)
	job, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "worker", now, time.Minute)
	if err != nil || job == nil {
		t.Fatalf("job=%#v err=%v", job, err)
	}
	job.Attempts = 100
	if err := store.RetryJob(ctx, *job, now.Add(time.Hour), "receipt_unavailable"); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := store.pool.QueryRow(ctx, `SELECT state FROM lark_bot_jobs WHERE id=$1`, job.ID).Scan(&state); err != nil || state != "queued" {
		t.Fatalf("state=%s err=%v", state, err)
	}
	next := testEvent("next-dispatch-input", event.ChatID, event.SenderID)
	if err := store.Enqueue(ctx, next); err != nil {
		t.Fatal(err)
	}
	claimed, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "worker", now, time.Minute)
	if err != nil && !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if claimed != nil {
		t.Fatal("后续普通输入越过未确认派发，可能使原配置失效")
	}
}

func TestPostgresConversationCardsKeepIndependentCheckpointsAndMonotonicViews(t *testing.T) {
	ctx, store := postgresTestStore(t)
	event := testEvent("card-views-event", "card-views-chat", "sender")
	if err := store.Enqueue(ctx, event); err != nil {
		t.Fatal(err)
	}
	job, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "worker", time.Now().Add(time.Second), time.Minute)
	if err != nil || job == nil {
		t.Fatalf("job=%#v %v", job, err)
	}
	s := Session{Provider: event.Provider, TenantID: event.TenantID, ChatID: event.ChatID, ScopeID: job.ReplyTo, UserID: "user", Mode: "fusion-bot", ConversationID: "conversation"}
	control := Reply{ID: "control", Event: event, Session: &s, Text: "会话控制", View: &imgateway.ConversationView{Control: &imgateway.SessionControlView{Revision: 1, Model: &imgateway.ModelRef{Model: "a"}}}}
	question := Reply{ID: "question", Event: event, Session: &s, Text: "选择方案", View: &imgateway.ConversationView{Question: &imgateway.UserQuestionView{ID: "q", Revision: 1, State: "pending"}}}
	answer := Reply{ID: "answer", Event: event, Session: &s, Text: "正在处理", Streaming: true, Related: []Reply{control, question}}
	if err = store.FinishJob(ctx, *job, &s, nil, &answer, nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		r, err := store.ClaimReply(ctx, event.Provider, event.TenantID, "deliver", time.Now().Add(time.Second), time.Minute)
		if err != nil || r == nil {
			t.Fatalf("reply %#v %v", r, err)
		}
		wire := r.GatewayReply()
		wire.ExternalMessageID = "external-" + r.ID
		if err = store.SaveReplyDelivery(ctx, wire, []byte(`{"opaque":true}`)); err != nil {
			t.Fatal(err)
		}
		if err = store.FinishReply(ctx, *r); err != nil {
			t.Fatal(err)
		}
	}
	save := func(value Reply) error {
		tx, err := store.pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if err = insertReply(ctx, tx, value, time.Now()); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	control.View = &imgateway.ConversationView{Control: &imgateway.SessionControlView{Revision: 3, Model: &imgateway.ModelRef{Model: "b"}}}
	if err = save(control); err != nil {
		t.Fatal(err)
	}
	stale := control
	stale.View = &imgateway.ConversationView{Control: &imgateway.SessionControlView{Revision: 2, Model: &imgateway.ModelRef{Model: "old"}}}
	if err = save(stale); err != nil {
		t.Fatal(err)
	}
	found, err := store.FindReply(ctx, "control")
	if err != nil {
		t.Fatal(err)
	}
	if found.View.Control.Model.Model != "b" || found.Revision != 2 || found.ExternalMessageID != "external-control" {
		t.Fatalf("control regressed or lost locator %#v", found)
	}
	question.View = &imgateway.ConversationView{Question: &imgateway.UserQuestionView{ID: "q", Revision: 2, State: "answered"}}
	if err = save(question); err != nil {
		t.Fatal(err)
	}
	found, err = store.FindReply(ctx, "question")
	if err != nil || found.View.Question.State != "answered" || found.ExternalMessageID != "external-question" {
		t.Fatalf("question %#v %v", found, err)
	}
	answer.Related = nil
	answer.Streaming = false
	answer.Text = "完成"
	if err = save(answer); err != nil {
		t.Fatal(err)
	}
	answer.Text = "迟到结果"
	if err = save(answer); !errors.Is(err, ErrConflict) {
		t.Fatalf("mutable answer accepted: %v", err)
	}
	// 一组卡片只要有一个冲突，任何新关联卡片都不能部分入库。
	answer.Related = []Reply{{ID: "must-rollback", Event: event, Text: "关联卡片"}}
	if err = save(answer); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflict=%v", err)
	}
	if _, err = store.FindReply(ctx, "must-rollback"); !errors.Is(err, ErrNotFound) {
		t.Fatal("related reply escaped transaction")
	}
}

func TestPostgresControlReceiptAcknowledgesRetryAfterCardChanged(t *testing.T) {
	ctx, store := postgresTestStore(t)
	event := testEvent("control-receipt-source", "receipt-chat", "sender")
	if err := store.Enqueue(ctx, event); err != nil {
		t.Fatal(err)
	}
	job, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "worker", time.Now().Add(time.Second), time.Minute)
	if err != nil || job == nil {
		t.Fatal(err)
	}
	session := Session{Provider: event.Provider, TenantID: event.TenantID, ChatID: event.ChatID, ScopeID: job.ReplyTo, UserID: "user", Mode: "fusion-bot"}
	reply := Reply{ID: "receipt-control", Event: event, Session: &session, Text: "会话控制", View: &imgateway.ConversationView{Control: &imgateway.SessionControlView{Revision: 1, CanNew: true}}}
	if err = store.FinishJob(ctx, *job, &session, nil, &reply, nil); err != nil {
		t.Fatal(err)
	}
	r, err := store.ClaimReply(ctx, event.Provider, event.TenantID, "delivery", time.Now().Add(time.Second), time.Minute)
	if err != nil || r == nil {
		t.Fatal(err)
	}
	wire := r.GatewayReply()
	wire.ExternalMessageID = "receipt-message"
	if err = store.SaveReplyDelivery(ctx, wire, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if err = store.FinishReply(ctx, *r); err != nil {
		t.Fatal(err)
	}
	_, backend, _ := newEngineFakes()
	handler, err := NewReplyActions(store, backend, nil)
	if err != nil {
		t.Fatal(err)
	}
	click := imgateway.CardActionEvent{Provider: event.Provider, TenantID: event.TenantID, ExternalChatID: event.ChatID, ExternalMessageID: "receipt-message", SenderExternalID: event.SenderID, Action: imgateway.CardAction{ReplyID: reply.ID, Action: "control_new", Control: &imgateway.ControlAction{Revision: 1}}}
	if err = handler.HandleCardAction(ctx, click); err != nil {
		t.Fatal(err)
	}
	session.Revision = 1
	session.ContextEpoch = 2
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = saveSession(ctx, tx, session); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	// 消息响应丢失后的同意图回调已入队，不能因会话更新向客户端报失败。
	if err = handler.HandleCardAction(ctx, click); err != nil {
		t.Fatalf("repeat rejected: %v", err)
	}
	click.SenderExternalID = "imposter"
	if err = handler.HandleCardAction(ctx, click); !errors.Is(err, imgateway.ErrForbidden) {
		t.Fatalf("receipt bypassed identity %v", err)
	}
}

func TestPostgresQuestionDeliveryRetryDoesNotExpireOrBlockLaterInput(t *testing.T) {
	ctx, store := postgresTestStore(t)
	e := testEvent("question-delivery", "question-delivery-chat", "sender")
	e.ControlAction = &imgateway.CardAction{Action: "question_answer", ReplyID: "question", Control: &imgateway.ControlAction{QuestionID: "q", QuestionRevision: 1, Answers: []byte(`{}`)}}
	if err := store.Enqueue(ctx, e); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(time.Second)
	job, err := store.ClaimJob(ctx, e.Provider, e.TenantID, "worker", now, time.Minute)
	if err != nil || job == nil {
		t.Fatal(err)
	}
	job.Attempts = 100
	if _, err = store.pool.Exec(ctx, `UPDATE lark_bot_jobs SET attempts=100 WHERE id=$1`, job.ID); err != nil {
		t.Fatal(err)
	}
	if err = store.RetryJob(ctx, *job, now.Add(time.Hour), "delivery_unavailable"); err != nil {
		t.Fatal(err)
	}
	var state string
	if err = store.pool.QueryRow(ctx, `SELECT state FROM lark_bot_jobs WHERE id=$1`, job.ID).Scan(&state); err != nil || state != "queued" {
		t.Fatalf("question lost: %s %v", state, err)
	}
	next := testEvent("next-input", e.ChatID, e.SenderID)
	if err = store.Enqueue(ctx, next); err != nil {
		t.Fatal(err)
	}
	accepted, err := store.ClaimJob(ctx, e.Provider, e.TenantID, "worker", now, time.Minute)
	if err != nil || accepted == nil || accepted.Event.EventID != next.EventID {
		t.Fatalf("question retry blocked lane: %#v %v", accepted, err)
	}
}
