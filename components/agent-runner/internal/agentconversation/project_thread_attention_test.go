package agentconversation

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func attentionMessages(t *testing.T, s *Store, parent api.Conversation) []api.Message {
	t.Helper()
	detail, err := s.Detail(t.Context(), parent.WorkspaceID, parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	var messages []api.Message
	for _, message := range detail.Messages {
		if projectThreadAttentionAction(message.Action) {
			messages = append(messages, message)
		}
	}
	return messages
}

// 纯 Thread 回执仍驱动 Agent 私下协调，但源消息与最终解释都不进入对人聊天渠道。
// 混合普通成员批次保持原展示合同，不能顺带隐藏普通协作。
func TestProjectThreadCoordinationBatchAndNativeReply(t *testing.T) {
	t.Parallel()
	for _, mixed := range []bool{false, true} {
		t.Run(map[bool]string{false: "thread-only", true: "mixed-member"}[mixed], func(t *testing.T) {
			s := openTest(t)
			p, parent, _ := threadFixture(t, s)
			source := parentThreadSource(t, s, parent)
			th := createThreadFixture(t, s, threadCreateRequest(p, parent, "child"))
			input := threadAcceptance(t, s, th, "work")
			input.ThreadSourceTurnID = source.ID
			if _, _, err := s.Accept(t.Context(), input, "work"); err != nil {
				t.Fatal(err)
			}
			finishInboxTurn(t, s, input)
			if mixed {
				inboxMember(t, s, api.Accept{Conversation: parent, Turn: source}, "member", "ready")
			}
			if err := s.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, source.ID, native.Event{Sequence: 1, Kind: "completed", Text: "已派发"}); err != nil {
				t.Fatal(err)
			}
			batches, err := s.PendingCollaboration(t.Context())
			if err != nil || len(batches) != 1 {
				t.Fatalf("batch=%+v err=%v", batches, err)
			}
			if mixed {
				batches[0] = mixedAttentionBatch(t, s, batches[0])
			}
			continued := inboxAcceptance(batches[0])
			continued.Conversation = parent
			accepted, _, err := s.Accept(t.Context(), continued, "continue")
			if err != nil {
				t.Fatal(err)
			}
			wantAction := projectThreadCoordinationAction
			if mixed {
				wantAction = "collaboration_receipt"
			}
			if accepted.Message.Action != wantAction || accepted.Message.Role != "system" {
				t.Fatalf("source=%+v", accepted.Message)
			}
			assertCoordinationReply(t, s, continued, mixed)
		})
	}
}

// 当前批次按类型分组；模拟存量混合批次，验证受理不会扩大内部渠道范围。
func mixedAttentionBatch(t *testing.T, s *Store, batch api.CollaborationBatch) api.CollaborationBatch {
	t.Helper()
	var raw []byte
	if err := s.db.QueryRow(`SELECT document FROM collaboration_receipts WHERE conversation=? AND json_extract(document,'$.sessionId')='member'`, batch.ConversationID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var receipt api.CollaborationReceipt
	if err := json.Unmarshal(raw, &receipt); err != nil {
		t.Fatal(err)
	}
	batch.Receipts = append(batch.Receipts, receipt)
	if _, err := s.db.Exec(`UPDATE collaboration_batches SET document=? WHERE id=?`, encode(batch), batch.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE collaboration_receipts SET batch=? WHERE id=?`, batch.ID, receipt.ID); err != nil {
		t.Fatal(err)
	}
	return batch
}

func assertCoordinationReply(t *testing.T, s *Store, input api.Accept, mixed bool) {
	t.Helper()
	finishInboxTurn(t, s, input)
	detail, err := s.Detail(t.Context(), input.Conversation.WorkspaceID, input.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	wantAction := projectThreadSummaryAction
	if mixed {
		wantAction = ""
	}
	for _, message := range detail.Messages {
		if message.ID == input.Turn.ID+"-reply" {
			if message.Role != "assistant" || message.Action != wantAction {
				t.Fatalf("reply=%+v", message)
			}
			return
		}
	}
	t.Fatal("missing internal final reply")
}

func TestProjectThreadChannelsRejectClientActions(t *testing.T) {
	t.Parallel()
	for _, action := range []string{projectThreadCoordinationAction, projectThreadSummaryAction, projectThreadFailedAction, projectThreadReviewedAction, projectThreadAttentionRequiredAction} {
		s := openTest(t)
		input := fixture(action)
		input.Message.Action = action
		if _, _, err := s.Accept(t.Context(), input, action); !errors.Is(err, ErrInvalid) {
			t.Fatalf("forged %s=%v", action, err)
		}
	}
}

// 正常等待/执行结束不等于失败；取消也不是应向人广播的确认故障。
func TestProjectThreadAttentionOnlyConfirmedFailure(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"completed", "input_required", "tool", "canceled", "failed", "interrupted", "blocked"} {
		t.Run(kind, func(t *testing.T) {
			s := openTest(t)
			p, parent, _ := threadFixture(t, s)
			source := parentThreadSource(t, s, parent)
			th := createThreadFixture(t, s, threadCreateRequest(p, parent, "child"))
			createThreadFixture(t, s, threadCreateRequest(p, parent, "other-child"))
			input := threadAcceptance(t, s, th, "work")
			input.ThreadSourceTurnID = source.ID
			a, _, err := s.Accept(t.Context(), input, "work")
			if err != nil {
				t.Fatal(err)
			}
			if err = s.Start(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "interrupted":
				err = s.FailInterrupted(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID)
			case "canceled":
				_, _, err = s.Cancel(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID, 2)
			default:
				event := native.Event{Sequence: 1, Kind: kind, Text: strings.Repeat("完整过程与证据", 1000), ErrorCode: "actual_failure"}
				if kind == "blocked" {
					event.Kind, event.ErrorCode = "failed", "thread_blocked"
				}
				err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID, event)
				if err == nil {
					err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID, event)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			messages := attentionMessages(t, s, parent)
			if kind != "failed" && kind != "interrupted" {
				if len(messages) != 0 {
					t.Fatalf("normal execution broadcast=%+v", messages)
				}
				return
			}
			assertThreadFailureAttention(t, s, parent, th, messages)
		})
	}
}

func assertThreadFailureAttention(t *testing.T, s *Store, parent api.Conversation, th api.Thread, messages []api.Message) {
	t.Helper()
	if len(messages) != 1 || messages[0].Action != projectThreadFailedAction || messages[0].TurnID != "" || len(messages[0].Text) > 200 {
		t.Fatalf("failure messages=%+v", messages)
	}
	refs := messages[0].ThreadReferences
	if len(refs) != 1 || refs[0].ConversationID != th.ID || refs[0].ProjectID != th.ProjectID {
		t.Fatalf("imprecise failure link=%+v", refs)
	}
	var raw []byte
	if err := s.db.QueryRow(`SELECT document FROM events WHERE conversation=? AND json_extract(document,'$.type')='project.thread.failed'`, parent.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var event api.Event
	var data struct {
		FailureCode string `json:"failureCode"`
		ThreadID    string `json:"threadId"`
	}
	if json.Unmarshal(raw, &event) != nil || json.Unmarshal(event.Data, &data) != nil || data.FailureCode == "" || data.ThreadID != th.ID || event.TurnID != "" {
		t.Fatalf("failure event=%s", raw)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(s.root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := reopened.Close(); err != nil {
			t.Error(err)
		}
	})
	if got := attentionMessages(t, reopened, parent); digest(got) != digest(messages) {
		t.Fatalf("not durable=%+v", got)
	}
}

// 必须由有交付证据的真实验收命令投影；完成与重放、同状态补注不重复广播。
func TestProjectThreadReviewAttentionIsActualAndIdempotent(t *testing.T) {
	t.Parallel()
	for _, status := range []api.ThreadReviewStatus{api.ThreadReviewAccepted, api.ThreadReviewRejected} {
		t.Run(string(status), func(t *testing.T) {
			s := openTest(t)
			p, parent, _ := threadFixture(t, s)
			th := completeThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "review-child")), "work")
			if got := attentionMessages(t, s, parent); len(got) != 0 {
				t.Fatalf("execution completion approved=%+v", got)
			}
			d := th.Overview.LatestDelivery
			review := api.ThreadReview{ExpectedRevision: th.Revision, Status: status, Note: strings.Repeat("真实验收结论", 100), DeliveryID: d.ID, DeliveryDigest: d.Digest, RequirementsRevision: d.RequirementsRevision, ExecutionGeneration: d.ExecutionGeneration}
			q := api.Request{Operation: "project.thread.review", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, IdempotencyKey: "review", Value: encode(review)}
			for range 2 {
				if _, err := s.ThreadOperation(t.Context(), q); err != nil {
					t.Fatal(err)
				}
			}
			messages := attentionMessages(t, s, parent)
			want := 0
			if status == api.ThreadReviewAccepted {
				want = 1
				if len(messages) != 1 || messages[0].Action != projectThreadReviewedAction || messages[0].Text != "Thread 验收通过。" || len(messages[0].ThreadReferences) != 1 || messages[0].ThreadReferences[0].ConversationID != th.ID {
					t.Fatalf("review attention=%+v", messages)
				}
			} else if len(messages) != 0 {
				t.Fatalf("internal rework broadcast=%+v", messages)
			}
			current, err := s.Thread(t.Context(), th.WorkspaceID, th.ID)
			if err != nil {
				t.Fatal(err)
			}
			review.ExpectedRevision, review.Note = current.Revision, "补充同状态验收记录"
			q.IdempotencyKey, q.Value = "same-status", encode(review)
			if _, err = s.ThreadOperation(t.Context(), q); err != nil {
				t.Fatal(err)
			}
			if got := attentionMessages(t, s, parent); len(got) != want {
				t.Fatalf("same-status broadcast=%+v", got)
			}
		})
	}
}

// 父会话关注事件写入失败必须回滚 Thread 终态，不可留下消息/事件半提交；重试仅记一次。
func TestProjectThreadFailureAttentionIsAtomic(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "atomic-child"))
	input := threadAcceptance(t, s, th, "work")
	accepted, _, err := s.Accept(t.Context(), input, "work")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`CREATE TRIGGER fail_attention BEFORE INSERT ON events WHEN json_extract(NEW.document,'$.type')='project.thread.failed' BEGIN SELECT RAISE(ABORT,'attention unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	if err = s.FailInterrupted(t.Context(), th.WorkspaceID, th.ID, accepted.Turn.ID); err == nil {
		t.Fatal("attention failure reported success")
	}
	if got := attentionMessages(t, s, parent); len(got) != 0 {
		t.Fatalf("partial attention persisted=%+v", got)
	}
	child, err := s.Detail(t.Context(), th.WorkspaceID, th.ID)
	if err != nil || len(child.Turns) != 1 || child.Turns[0].Status != "queued" {
		t.Fatalf("partial failure persisted=%+v err=%v", child.Turns, err)
	}
	if _, err = s.db.Exec(`DROP TRIGGER fail_attention`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = s.FailInterrupted(t.Context(), th.WorkspaceID, th.ID, accepted.Turn.ID); err != nil {
			t.Fatal(err)
		}
	}
	child, err = s.Detail(t.Context(), th.WorkspaceID, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	replayThreadFailureProjection(t, s, child.Turns[0])
	if got := attentionMessages(t, s, parent); len(got) != 1 {
		t.Fatalf("retry failure attention=%+v", got)
	}
	detail, err := s.Detail(t.Context(), parent.WorkspaceID, parent.ID)
	if err != nil || len(detail.Turns) != 0 {
		t.Fatalf("failure created fake parent turn=%+v err=%v", detail.Turns, err)
	}
}

func replayThreadFailureProjection(t *testing.T, s *Store, turn api.Turn) {
	t.Helper()
	tx, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err = s.projectThreadFailure(t.Context(), tx, turn); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestProjectThreadCoordinationDoesNotTreatAttentionAsFailure(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	_, parent, _ := threadFixture(t, s)
	tx, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, status := range []string{"ready", "attention_required", "input_required", "failed"} {
		batch := api.CollaborationBatch{Receipts: []api.CollaborationReceipt{{Kind: "project_thread", WorkspaceID: parent.WorkspaceID, ConversationID: parent.ID, Status: status}}}
		internal, err := s.projectThreadCoordination(t.Context(), tx, parent, batch)
		if err != nil || !internal {
			t.Fatalf("%s coordination=%v err=%v", status, internal, err)
		}
	}
}

func TestCoordinationSummaryAndAutoAcceptByRepoChanges(t *testing.T) {
	t.Parallel()
	for _, hasRepoChanges := range []bool{false, true} {
		t.Run(map[bool]string{false: "readonly-auto-accept", true: "code-pending-review"}[hasRepoChanges], func(t *testing.T) {
			s := openTest(t)
			p, parent, _ := threadFixture(t, s)
			s.SetThreadWorkspace(&capturingThreadWorkspace{changed: hasRepoChanges})
			source := parentThreadSource(t, s, parent)
			th := createThreadFixture(t, s, threadCreateRequest(p, parent, "child-repo", "repo"))
			input := threadAcceptance(t, s, th, "work")
			input.ThreadSourceTurnID = source.ID
			if _, _, err := s.Accept(t.Context(), input, "work"); err != nil {
				t.Fatal(err)
			}
			finishInboxTurn(t, s, input)
			th, err := s.Thread(t.Context(), th.WorkspaceID, th.ID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.ThreadOperation(t.Context(), api.Request{
				Operation: "project.thread.delivery.capture", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID,
				Value: encode(map[string]string{"deliveryId": th.Overview.LatestDelivery.ID}),
			}); err != nil {
				t.Fatal(err)
			}
			if err = s.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, source.ID, native.Event{Sequence: 1, Kind: "completed", Text: "已派发"}); err != nil {
				t.Fatal(err)
			}
			batches, err := s.PendingCollaboration(t.Context())
			if err != nil || len(batches) != 1 {
				t.Fatalf("batches=%+v err=%v", batches, err)
			}
			coord := inboxAcceptance(batches[0])
			coord.Conversation = parent
			if _, _, err = s.Accept(t.Context(), coord, "coord"); err != nil {
				t.Fatal(err)
			}
			finishInboxTurn(t, s, coord)
			assertSummaryMessage(t, s, parent, coord.Turn.ID+"-reply", projectThreadSummaryAction)
			updated, err := s.Thread(t.Context(), th.WorkspaceID, th.ID)
			if err != nil {
				t.Fatal(err)
			}
			if hasRepoChanges {
				if updated.ReviewStatus != api.ThreadReviewPending || updated.Overview.BoardColumn != "review" {
					t.Fatalf("code thread auto-accepted=%+v", updated)
				}
				return
			}
			if updated.ReviewStatus != api.ThreadReviewAccepted || updated.ReviewNote != "只读分析交付已由主会话汇总" || updated.Overview.BoardColumn != "done" {
				t.Fatalf("readonly thread not auto-accepted=%+v", updated)
			}
			if got := attentionMessages(t, s, parent); len(got) != 0 {
				t.Fatalf("redundant review attention=%+v", got)
			}
			var reviews int
			if err = s.db.QueryRow(`SELECT count(*) FROM project_source_events WHERE project=? AND json_extract(document,'$.type')='review.recorded' AND json_extract(document,'$.threadId')=?`, p.ID, th.ID).Scan(&reviews); err != nil || reviews != 1 {
				t.Fatalf("review.recorded count=%d err=%v", reviews, err)
			}
		})
	}
}

func TestCoordinationReworkOrDispatchKeepsReplyInternal(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"turn-dispatch", "record-dispatch", "rejected-thread"} {
		t.Run(kind, func(t *testing.T) {
			s := openTest(t)
			p, parent, _ := threadFixture(t, s)
			source := parentThreadSource(t, s, parent)
			th := createThreadFixture(t, s, threadCreateRequest(p, parent, "child"))
			input := threadAcceptance(t, s, th, "work")
			input.ThreadSourceTurnID = source.ID
			if _, _, err := s.Accept(t.Context(), input, "work"); err != nil {
				t.Fatal(err)
			}
			finishInboxTurn(t, s, input)
			if err := s.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, source.ID, native.Event{Sequence: 1, Kind: "completed", Text: "已派发"}); err != nil {
				t.Fatal(err)
			}
			batches, err := s.PendingCollaboration(t.Context())
			if err != nil || len(batches) != 1 {
				t.Fatalf("batches=%+v err=%v", batches, err)
			}
			coord := inboxAcceptance(batches[0])
			coord.Conversation = parent
			if _, _, err = s.Accept(t.Context(), coord, "coord"); err != nil {
				t.Fatal(err)
			}
			if err = s.Start(t.Context(), parent.WorkspaceID, parent.ID, coord.Turn.ID); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "turn-dispatch":
				rework := threadAcceptance(t, s, th, "rework")
				rework.ThreadSourceTurnID = coord.Turn.ID
				if _, _, err = s.Accept(t.Context(), rework, "rework"); err != nil {
					t.Fatal(err)
				}
			case "record-dispatch":
				rec := api.ProjectDispatchRecord{Authority: api.ProjectDispatchAuthority{WorkspaceID: p.WorkspaceID, ProjectID: p.ID, ParentConversationID: parent.ID}, SourceTurn: coord.Turn.ID, Operation: api.ProjectDispatchOperation{ID: "op-1", Revision: 1, Phase: "accepted", ThreadID: th.ID}}
				if _, err = s.db.Exec(`INSERT INTO project_dispatch_records(id,workspace,project,parent,work,operation_revision,document) VALUES(?,?,?,?,?,?,?)`, "op-1", p.WorkspaceID, p.ID, parent.ID, "w-1", 1, encode(rec)); err != nil {
					t.Fatal(err)
				}
			case "rejected-thread":
				cur, _ := s.Thread(t.Context(), th.WorkspaceID, th.ID)
				d := cur.Overview.LatestDelivery
				if _, err = s.ThreadOperation(t.Context(), api.Request{
					Operation: "project.thread.review", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, IdempotencyKey: "reject",
					Value: encode(api.ThreadReview{DeliveryID: d.ID, DeliveryDigest: d.Digest, Status: api.ThreadReviewRejected, Note: "退回返工", ExpectedRevision: cur.Revision}),
				}); err != nil {
					t.Fatal(err)
				}
			}
			if err = s.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, coord.Turn.ID, native.Event{Sequence: 1, Kind: "completed", Text: "内部协调"}); err != nil {
				t.Fatal(err)
			}
			assertSummaryMessage(t, s, parent, coord.Turn.ID+"-reply", projectThreadCoordinationAction)
			updated, _ := s.Thread(t.Context(), th.WorkspaceID, th.ID)
			if updated.ReviewStatus == api.ThreadReviewAccepted {
				t.Fatalf("unexpected auto-accept=%+v", updated)
			}
		})
	}
}

func TestThreadEmployeeCollaborationContinuationPreservesReceiptChain(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	s := f.store
	p, parent, source := f.authority, f.parent, f.source
	record := f.record(t, "emp-work")
	record.SourceTurn = source.ID
	if _, err := f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &record}); err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	current, err := dispatchRecord(t.Context(), tx, p, "emp-work", 1)
	if err != nil {
		t.Fatal(err)
	}
	current.PreparationKind = "thread"
	if err = saveProjectDispatch(t.Context(), tx, current); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	prepOut, err := f.call(t.Context(), api.DispatchClaim, api.ProjectDispatchCommand{})
	if err != nil {
		t.Fatal(err)
	}
	prepClaim := prepOut.(api.ProjectDispatchPreparation).Claim
	if _, err = f.call(t.Context(), api.DispatchPrepared, api.ProjectDispatchCommand{Prepared: &api.ProjectDispatchPrepared{Claim: prepClaim, Disposition: "allow"}}); err != nil {
		t.Fatal(err)
	}
	server := &Server{store: s, generation: 7}
	current, err = s.claimLocalDispatch(t.Context(), map[string]time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	th, err := server.prepareLocalDispatchThread(t.Context(), current)
	if err != nil {
		t.Fatal(err)
	}
	tx, err = s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	current, err = dispatchRecord(t.Context(), tx, p, "emp-work", 1)
	if err != nil {
		t.Fatal(err)
	}
	current.PreparationKind = "admission"
	current.LeaseUntil = time.Time{}
	current.Operation.Phase = "submitting"
	current.Operation.ExecutionGeneration = th.ExecutionGeneration
	current.AuthorizedUntil = time.Time{}
	if err = saveProjectDispatch(t.Context(), tx, current); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	out, err := f.call(t.Context(), api.DispatchClaim, api.ProjectDispatchCommand{})
	if err != nil {
		t.Fatal(err)
	}
	claim := out.(api.ProjectDispatchPreparation).Claim
	first := managedThreadAcceptance(t, s, th, "first")
	first.ThreadSourceTurnID = source.ID
	first.ThreadSourceMessageID = source.MessageID
	first.ProjectDispatch = &claim
	acceptedFirst, _, err := s.Accept(t.Context(), first, record.SubmitKey)
	if err != nil {
		t.Fatal(err)
	}
	inboxMember(t, s, first, "specialist", "ready")
	finishInboxTurn(t, s, first)
	batches, err := s.PendingCollaboration(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var threadBatch *api.CollaborationBatch
	for i := range batches {
		if batches[i].ConversationID == th.ID {
			threadBatch = &batches[i]
		}
	}
	if threadBatch == nil {
		t.Fatalf("missing employee batch in thread: %+v", batches)
	}
	cont := inboxAcceptance(*threadBatch)
	cont.Conversation = acceptedFirst.Conversation
	cont.Turn.WorkspaceID = th.WorkspaceID
	continued, created, err := s.Accept(t.Context(), cont, "thread-emp-continue")
	if err != nil || !created {
		t.Fatalf("thread employee continuation failed=%+v created=%v err=%v", continued, created, err)
	}
	if continued.Turn.ThreadSourceTurnID != source.ID || continued.Turn.ThreadSourceMessageID != source.MessageID || continued.Turn.WorkItemID != th.WorkItemID || continued.Turn.ExecutionGeneration != th.ExecutionGeneration {
		t.Fatalf("lost source binding=%+v", continued.Turn)
	}
	replay, created, err := s.Accept(t.Context(), cont, "thread-emp-continue")
	if err != nil || created || replay.Turn.ID != continued.Turn.ID {
		t.Fatalf("replay failed=%+v created=%v err=%v", replay, created, err)
	}
	if err = s.Start(t.Context(), th.WorkspaceID, th.ID, continued.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, continued.Turn.ID, native.Event{Sequence: 1, Kind: "completed", Text: "## Summary\n员工协作完成。"}); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM collaboration_receipts WHERE conversation=? AND json_extract(document,'$.kind')='project_thread' AND json_extract(document,'$.invocationId')=? AND json_extract(document,'$.sourceTurnId')=?`, parent.ID, continued.Turn.ID, source.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("continuation receipt missing count=%d err=%v", count, err)
	}
}

func TestCollaborationThreadSourceGuardsAndEmptyReply(t *testing.T) {
	t.Parallel()
	if _, _, ok := collaborationThreadSource(1, nil); ok {
		t.Fatal("empty sources inherited")
	}
	same := api.Turn{ID: "t1", ThreadSourceTurnID: "src-1", ThreadSourceMessageID: "msg-1", ExecutionGeneration: 2}
	diffTurn := api.Turn{ID: "t2", ThreadSourceTurnID: "src-2", ThreadSourceMessageID: "msg-1", ExecutionGeneration: 2}
	diffGen := api.Turn{ID: "t3", ThreadSourceTurnID: "src-1", ThreadSourceMessageID: "msg-1", ExecutionGeneration: 1}
	if _, _, ok := collaborationThreadSource(2, []api.Turn{same, diffTurn}); ok {
		t.Fatal("mismatched source turn inherited")
	}
	if _, _, ok := collaborationThreadSource(2, []api.Turn{same, diffGen}); ok {
		t.Fatal("mismatched generation inherited")
	}
	turnID, msgID, ok := collaborationThreadSource(2, []api.Turn{same, same})
	if !ok || turnID != "src-1" || msgID != "msg-1" {
		t.Fatalf("matching sources=%q %q %v", turnID, msgID, ok)
	}

	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	source := parentThreadSource(t, s, parent)
	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "empty-coord"))
	in := threadAcceptance(t, s, th, "work")
	in.ThreadSourceTurnID = source.ID
	if _, _, err := s.Accept(t.Context(), in, "work"); err != nil {
		t.Fatal(err)
	}
	finishInboxTurn(t, s, in)
	if err := s.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, source.ID, native.Event{Sequence: 1, Kind: "completed", Text: "已派发"}); err != nil {
		t.Fatal(err)
	}
	batches, err := s.PendingCollaboration(t.Context())
	if err != nil || len(batches) != 1 {
		t.Fatalf("batches=%+v err=%v", batches, err)
	}
	coord := inboxAcceptance(batches[0])
	coord.Conversation = parent
	if _, _, err = s.Accept(t.Context(), coord, "coord-empty"); err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), parent.WorkspaceID, parent.ID, coord.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, coord.Turn.ID, native.Event{Sequence: 1, Kind: "completed", Text: "   "}); err != nil {
		t.Fatal(err)
	}
	updated, _ := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if updated.ReviewStatus == api.ThreadReviewAccepted {
		t.Fatalf("whitespace coordination reply auto-accepted=%+v", updated)
	}
}

func TestCoordinationSummaryPublishesThreadReferencesAndSkipsPlaceholder(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	source := parentThreadSource(t, s, parent)
	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "ref-summary"))
	in := threadAcceptance(t, s, th, "work")
	in.ThreadSourceTurnID = source.ID
	if _, _, err := s.Accept(t.Context(), in, "work"); err != nil {
		t.Fatal(err)
	}
	finishInboxTurn(t, s, in)
	if err := s.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, source.ID, native.Event{Sequence: 1, Kind: "completed", Text: "已派发"}); err != nil {
		t.Fatal(err)
	}
	batches, err := s.PendingCollaboration(t.Context())
	if err != nil || len(batches) != 1 {
		t.Fatalf("batches=%+v err=%v", batches, err)
	}
	coord := inboxAcceptance(batches[0])
	coord.Conversation = parent
	if _, _, err = s.Accept(t.Context(), coord, "coord-ref"); err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), parent.WorkspaceID, parent.ID, coord.Turn.ID); err != nil {
		t.Fatal(err)
	}
	// 先验证无正文的默认占位文案不会被公开。
	if err = s.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, coord.Turn.ID, native.Event{Sequence: 1, Kind: "completed", Text: ""}); err != nil {
		t.Fatal(err)
	}
	assertSummaryMessage(t, s, parent, coord.Turn.ID+"-reply", projectThreadCoordinationAction)

	// 再验证真实总结在 message.updated 事件本身就附带了 ThreadReferences。
	s2 := openTest(t)
	p2, parent2, _ := threadFixture(t, s2)
	source2 := parentThreadSource(t, s2, parent2)
	th2 := createThreadFixture(t, s2, threadCreateRequest(p2, parent2, "ref-summary-2"))
	in2 := threadAcceptance(t, s2, th2, "work2")
	in2.ThreadSourceTurnID = source2.ID
	if _, _, err = s2.Accept(t.Context(), in2, "work2"); err != nil {
		t.Fatal(err)
	}
	finishInboxTurn(t, s2, in2)
	if err = s2.AppendNative(t.Context(), parent2.WorkspaceID, parent2.ID, source2.ID, native.Event{Sequence: 1, Kind: "completed", Text: "已派发"}); err != nil {
		t.Fatal(err)
	}
	batches2, err := s2.PendingCollaboration(t.Context())
	if err != nil || len(batches2) != 1 {
		t.Fatalf("batches2=%+v err=%v", batches2, err)
	}
	coord2 := inboxAcceptance(batches2[0])
	coord2.Conversation = parent2
	if _, _, err = s2.Accept(t.Context(), coord2, "coord-ref-2"); err != nil {
		t.Fatal(err)
	}
	finishInboxTurn(t, s2, coord2)
	detail, err := s2.Detail(t.Context(), parent2.WorkspaceID, parent2.ID)
	if err != nil {
		t.Fatal(err)
	}
	foundUpdatedRef := false
	for _, ev := range detail.Events {
		if ev.Type != "message.updated" || ev.TurnID != coord2.Turn.ID {
			continue
		}
		var payload struct {
			Message api.Message `json:"message"`
		}
		if json.Unmarshal(ev.Data, &payload) == nil && payload.Message.Action == projectThreadSummaryAction && len(payload.Message.ThreadReferences) == 1 && payload.Message.ThreadReferences[0].ConversationID == th2.ID {
			foundUpdatedRef = true
		}
	}
	if !foundUpdatedRef {
		t.Fatalf("message.updated event missing threadReferences: %+v", detail.Events)
	}
}

func assertSummaryMessage(t *testing.T, s *Store, conv api.Conversation, id, wantAction string) {
	t.Helper()
	detail, err := s.Detail(t.Context(), conv.WorkspaceID, conv.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range detail.Messages {
		if m.ID == id {
			if m.Action != wantAction {
				t.Fatalf("message %s action=%q, want %q", id, m.Action, wantAction)
			}
			return
		}
	}
	t.Fatalf("missing message %s", id)
}
