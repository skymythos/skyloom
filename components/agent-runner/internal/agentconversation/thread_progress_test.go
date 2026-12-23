package agentconversation

import (
	"encoding/json"
	"errors"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	"testing"
	"time"
)

// token、心跳和普通更新时间不构成业务进展，不能让卡片显示虚假的最近推进。
func TestThreadProgressIgnoresTokenHeartbeatAndUpdatedAt(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := bindThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "progress")), 1)
	if th.Overview.Progress != nil || th.Overview.LastProgressAt != nil {
		t.Fatal("empty thread invented progress")
	}
	a, _, err := s.Accept(t.Context(), managedThreadAcceptance(t, s, th, "work"), "work")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID); err != nil {
		t.Fatal(err)
	}
	before, _ := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if before.Overview.Progress == nil || before.Overview.Progress.Kind != "turn.running" {
		t.Fatalf("start progress=%+v", before.Overview)
	}
	for index, kind := range []string{"text_delta", "heartbeat"} {
		if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID, native.Event{Sequence: uint64(index + 1), Kind: kind, Text: "incremental"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.db.ExecContext(t.Context(), `UPDATE project_threads SET document=json_set(document,'$.updatedAt',?) WHERE id=?`, time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano), th.ID); err != nil {
		t.Fatal(err)
	}
	after, _ := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if string(encode(before.Overview.Progress)) != string(encode(after.Overview.Progress)) || !before.Overview.LastProgressAt.Equal(*after.Overview.LastProgressAt) {
		t.Fatalf("heartbeat advanced progress=%+v", after.Overview)
	}
	if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID, native.Event{Sequence: 3, Kind: "input_required", Text: "需要信息"}); err != nil {
		t.Fatal(err)
	}
	waiting, _ := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if waiting.Overview.Progress.Kind != "input_required" {
		t.Fatalf("wait progress=%+v", waiting.Overview)
	}
}

// 损坏的持久问题不能被看板误报为没有阻塞；读取应显式失败。
func TestThreadOverviewRejectsCorruptPendingQuestion(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "corrupt-question"))
	a, _, err := s.Accept(t.Context(), managedThreadAcceptance(t, s, th, "wait"), "wait")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID); err != nil {
		t.Fatal(err)
	}
	question, err := s.CreateQuestion(t.Context(), uq.CreateRequest{QuestionID: "corrupt-question", IdempotencyKey: "corrupt-question", WorkspaceID: th.WorkspaceID, ConversationID: th.ID, TurnID: a.Turn.ID, Message: "请选择", Schema: questionSchema, WaitOwnerInstance: "runner-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(t.Context(), `UPDATE user_questions SET document=? WHERE id=?`, []byte("{"), question.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Thread(t.Context(), th.WorkspaceID, th.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("corrupt question reported as healthy thread: %v", err)
	}
}

// 返工后旧代次即便留有更晚时间戳的事件，也不能倒灌新代次进展。
func TestThreadProgressFencesOldGenerationAndTracksDelivery(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := bindThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "progress-generation")), 1)
	th = completeThreadFixture(t, s, th, "first")
	d := th.Overview.LatestDelivery
	if th.Overview.Progress == nil || th.Overview.Progress.Kind != "delivery.created" || !th.Overview.LastProgressAt.Equal(d.CreatedAt) {
		t.Fatalf("delivery progress=%+v", th.Overview)
	}
	th = bindThreadFixture(t, s, th, 2)
	tx, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	event := api.Event{TurnID: d.TurnID, Sequence: 900, Type: "turn.running", Data: encode(map[string]string{"status": "running"}), OccurredAt: time.Now().UTC().Add(time.Hour)}
	if _, err = appendEvent(t.Context(), tx, th.ID, event); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	current, err := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Overview.Progress != nil || current.Overview.LastProgressAt != nil {
		t.Fatalf("old generation advanced progress=%+v", current.Overview)
	}
}

// 原生问题后心跳不能解除等待；受管回答事件才恢复执行，并保留真实等待起点。
func TestThreadNativeWaitSurvivesHeartbeatUntilAnswer(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "native-wait"))
	a, _, err := s.Accept(t.Context(), managedThreadAcceptance(t, s, th, "wait"), "wait")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID, native.Event{Sequence: 1, Kind: "question", Text: "请确认"}); err != nil {
		t.Fatal(err)
	}
	waiting, _ := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	at := waiting.Overview.Blocker.WaitingSince
	if at == nil {
		t.Fatal("question timestamp missing")
	}
	for index, kind := range []string{"heartbeat", "message"} {
		if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID, native.Event{Sequence: uint64(index + 2), Kind: kind, Text: "token"}); err != nil {
			t.Fatal(err)
		}
	}
	after, _ := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if after.Overview.ExecutionState != "waiting_input" || !at.Equal(*after.Overview.Blocker.WaitingSince) {
		t.Fatalf("heartbeat cleared wait=%+v", after.Overview)
	}
	tx, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	current, err := s.turn(t.Context(), tx, th.WorkspaceID, th.ID, a.Turn.ID)
	if err != nil {
		t.Fatal(err)
	}
	event := api.Event{TurnID: a.Turn.ID, Sequence: current.NextEventSequence, Type: "question.updated", Data: encode(map[string]string{"state": "answered"}), OccurredAt: time.Now().UTC()}
	current.NextEventSequence++
	if _, err = appendEvent(t.Context(), tx, th.ID, event); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.ExecContext(t.Context(), `UPDATE turns SET document=? WHERE id=?`, encode(current), current.ID); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	resumed, err := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if err != nil || resumed.Overview.ExecutionState != "running" {
		t.Fatalf("answer did not resume=%+v %v", resumed.Overview, err)
	}
}

// 结构化问题使用真实CreatedAt；旧记录无起点时保持未知，回答后恢复运行。
func TestThreadStructuredWaitUsesQuestionAuthority(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "structured-wait"))
	a, _, err := s.Accept(t.Context(), managedThreadAcceptance(t, s, th, "wait"), "wait")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID); err != nil {
		t.Fatal(err)
	}
	question, err := s.CreateQuestion(t.Context(), uq.CreateRequest{QuestionID: "structured-question", IdempotencyKey: "structured-question", WorkspaceID: th.WorkspaceID, ConversationID: th.ID, TurnID: a.Turn.ID, Message: "请选择", Schema: questionSchema, WaitOwnerInstance: "runner-1"})
	if err != nil {
		t.Fatal(err)
	}
	waiting, err := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if err != nil || waiting.Overview.Blocker == nil || !waiting.Overview.Blocker.WaitingSince.Equal(question.CreatedAt) {
		t.Fatalf("question origin=%+v %v", waiting.Overview, err)
	}
	if waiting.Overview.Progress.Kind != "question.pending" {
		t.Fatalf("question progress=%+v", waiting.Overview.Progress)
	}
	if _, err = s.db.ExecContext(t.Context(), `UPDATE user_questions SET document=json_remove(document,'$.createdAt') WHERE id=?`, question.ID); err != nil {
		t.Fatal(err)
	}
	legacy, err := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if err != nil || legacy.Overview.ExecutionState != "waiting_input" || legacy.Overview.Blocker.WaitingSince != nil {
		t.Fatalf("legacy wait origin invented=%+v %v", legacy.Overview, err)
	}
	if _, err = s.RespondQuestion(t.Context(), th.WorkspaceID, th.ID, uq.RespondRequest{QuestionID: question.ID, Action: uq.ActionAccept, Answers: json.RawMessage(`{"choice":"a"}`), ExpectedRevision: question.Revision, IdempotencyKey: "answer-structured"}); err != nil {
		t.Fatal(err)
	}
	resumed, err := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if err != nil || resumed.Overview.ExecutionState != "running" || resumed.Overview.Progress.Kind != "question.answered" {
		t.Fatalf("question answer=%+v %v", resumed.Overview, err)
	}
}

func TestThreadProgressTracksMilestonesAndIgnoresReadsAndFailedTools(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := bindThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "milestones")), 1)
	a, _, err := s.Accept(t.Context(), managedThreadAcceptance(t, s, th, "work"), "work")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID); err != nil {
		t.Fatal(err)
	}
	start, _ := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	// 只读工具、运行中工具、失败工具均不应推进可信进展
	for _, ev := range []native.Event{
		{Sequence: 1, Kind: "tool", ToolID: "t1", Status: "completed", Data: json.RawMessage(`{"kind":"read"}`)},
		{Sequence: 2, Kind: "tool", ToolID: "t2", Status: "in_progress", Data: json.RawMessage(`{"kind":"execute"}`)},
		{Sequence: 3, Kind: "tool", ToolID: "t3", Status: "failed", Data: json.RawMessage(`{"kind":"execute"}`)},
	} {
		if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID, ev); err != nil {
			t.Fatal(err)
		}
	}
	unchanged, _ := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if unchanged.Overview.Progress.SourceRef != start.Overview.Progress.SourceRef {
		t.Fatalf("read/in_progress/failed tool unexpectedly advanced progress: %+v", unchanged.Overview.Progress)
	}
	// 完成的 edit/execute、plan、native_pass 均应推进可信进展
	if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID, native.Event{Sequence: 4, Kind: "tool", ToolID: "t4", Status: "completed", Data: json.RawMessage(`{"kind":"edit"}`)}); err != nil {
		t.Fatal(err)
	}
	afterEdit, _ := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if afterEdit.Overview.Progress.Kind != "agent.tool" {
		t.Fatalf("expected agent.tool progress, got %+v", afterEdit.Overview.Progress)
	}
	if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID, native.Event{Sequence: 5, Kind: "plan"}); err != nil {
		t.Fatal(err)
	}
	afterPlan, _ := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if afterPlan.Overview.Progress.Kind != "agent.plan" {
		t.Fatalf("expected agent.plan progress, got %+v", afterPlan.Overview.Progress)
	}
	if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID, native.Event{Sequence: 6, Kind: "native_pass"}); err != nil {
		t.Fatal(err)
	}
	afterPass, _ := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if afterPass.Overview.Progress.Kind != "agent.native_pass" {
		t.Fatalf("expected agent.native_pass progress, got %+v", afterPass.Overview.Progress)
	}
}
