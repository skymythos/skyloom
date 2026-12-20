package agentconversation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

var questionSchema = json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"choice":{"type":"string","enum":["a","b"]}},"required":["choice"]}`)

func TestCanonicalQuestionSchemaPreservesJSONNumbers(t *testing.T) {
	t.Parallel()
	first, err := canonicalQuestionSchema(json.RawMessage(`{"maximum":9007199254740992,"type":"number"}`))
	if err != nil {
		t.Fatal(err)
	}
	reordered, err := canonicalQuestionSchema(json.RawMessage(`{"type":"number","maximum":9007199254740992}`))
	if err != nil || !bytes.Equal(first, reordered) {
		t.Fatalf("object order affected canonical schema: %s %s %v", first, reordered, err)
	}
	different, err := canonicalQuestionSchema(json.RawMessage(`{"maximum":9007199254740993,"type":"number"}`))
	if err != nil || bytes.Equal(first, different) {
		t.Fatalf("distinct JSON numbers collapsed: %s %s %v", first, different, err)
	}
}

func createQuestionFixture(t *testing.T, s *Store, id string, expires *time.Time) uq.Question {
	t.Helper()
	ctx := context.Background()
	accepted, _, err := s.Accept(ctx, fixture(id), "accept-"+id)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(ctx, "workspace", id, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	q, err := s.CreateQuestion(ctx, uq.CreateRequest{QuestionID: "question-" + id, IdempotencyKey: "create-" + id, WorkspaceID: "workspace", ConversationID: id, TurnID: accepted.Turn.ID, Message: "请选择", Schema: questionSchema, ExpiresAt: expires, WaitOwnerInstance: "runner-1"})
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func TestQuestionRestartLeavesPendingAnswerableAndInterruptsWait(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	s, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	q := createQuestionFixture(t, s, "restart", nil)
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetQuestion(context.Background(), "workspace", "restart", q.ID)
	if err != nil || got.State != uq.StatePending || got.WaitState != uq.WaitInterrupted {
		t.Fatalf("after restart %#v %v", got, err)
	}
	answered, err := s.RespondQuestion(context.Background(), "workspace", "restart", uq.RespondRequest{QuestionID: q.ID, Action: uq.ActionAccept, Answers: json.RawMessage(`{"choice":"a"}`), ExpectedRevision: got.Revision, IdempotencyKey: "late-answer"})
	if err != nil || answered.State != uq.StateAnswered || answered.DeliveryState != uq.DeliveryPending {
		t.Fatalf("late answer %#v %v", answered, err)
	}
}

func TestQuestionScopeCASAndIdempotency(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := createQuestionFixture(t, s, "scope", nil)
	ctx := context.Background()
	if _, err := s.GetQuestion(ctx, "other", "scope", q.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("scope error %v", err)
	}
	in := uq.RespondRequest{QuestionID: q.ID, Action: uq.ActionAccept, Answers: json.RawMessage(`{"choice":"a"}`), ExpectedRevision: q.Revision, IdempotencyKey: "answer"}
	first, err := s.RespondQuestion(ctx, "workspace", "scope", in)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.RespondQuestion(ctx, "workspace", "scope", in)
	if err != nil || again.Revision != first.Revision {
		t.Fatalf("replay %#v %v", again, err)
	}
	in.Answers = json.RawMessage(`{"choice":"b"}`)
	if _, err = s.RespondQuestion(ctx, "workspace", "scope", in); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed replay %v", err)
	}
	if _, err = s.RespondQuestion(ctx, "workspace", "scope", uq.RespondRequest{QuestionID: q.ID, Action: uq.ActionAccept, Answers: json.RawMessage(`{"choice":"b"}`), ExpectedRevision: q.Revision, IdempotencyKey: "answer-2"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("CAS %v", err)
	}
}

func TestCreateQuestionReusesEquivalentDeliveredAnswer(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := createQuestionFixture(t, s, "reuse-answer", nil)
	answered, err := s.RespondQuestion(t.Context(), "workspace", "reuse-answer", uq.RespondRequest{QuestionID: q.ID, Action: uq.ActionAccept, Answers: json.RawMessage(`{"choice":"a"}`), ExpectedRevision: q.Revision, IdempotencyKey: "answer-reuse"})
	if err != nil {
		t.Fatal(err)
	}
	returned, err := s.MarkQuestionReturned(t.Context(), "workspace", "reuse-answer", uq.ReturnRequest{QuestionID: answered.ID, WaitOwnerInstance: "runner-1"})
	if err != nil {
		t.Fatal(err)
	}

	reorderedSchema := json.RawMessage(`{"required":["choice"],"properties":{"choice":{"enum":["a","b"],"type":"string"}},"additionalProperties":false,"type":"object"}`)
	reused, err := s.CreateQuestion(t.Context(), uq.CreateRequest{QuestionID: "question-reuse-second", IdempotencyKey: "create-reuse-second", WorkspaceID: "workspace", ConversationID: "reuse-answer", TurnID: q.TurnID, Message: " 请选择 ", Schema: reorderedSchema, WaitOwnerInstance: "runner-2"})
	if err != nil {
		t.Fatal(err)
	}
	if reused.ID != q.ID || reused.Revision != returned.Revision || reused.WaitOwnerInstance != "runner-1" {
		t.Fatalf("did not preserve delivered question: %#v", reused)
	}
	var questions int
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM user_questions WHERE conversation=?`, "reuse-answer").Scan(&questions); err != nil || questions != 1 {
		t.Fatalf("questions=%d err=%v", questions, err)
	}
	var commandQuestion string
	if err = s.db.QueryRow(`SELECT question FROM user_question_commands WHERE workspace=? AND key=?`, "workspace", "create-reuse-second").Scan(&commandQuestion); err != nil || commandQuestion != q.ID {
		t.Fatalf("command question=%q err=%v", commandQuestion, err)
	}
	retry, err := s.CreateQuestion(t.Context(), uq.CreateRequest{QuestionID: "question-reuse-second", IdempotencyKey: "create-reuse-second", WorkspaceID: "workspace", ConversationID: "reuse-answer", TurnID: q.TurnID, Message: " 请选择 ", Schema: reorderedSchema, WaitOwnerInstance: "runner-3"})
	if err != nil || retry.ID != q.ID {
		t.Fatalf("reused command retry %#v %v", retry, err)
	}
	differentArrayOrder := json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"choice":{"type":"string","enum":["b","a"]}},"required":["choice"]}`)
	created, err := s.CreateQuestion(t.Context(), uq.CreateRequest{QuestionID: "question-reuse-array-order", IdempotencyKey: "create-reuse-array-order", WorkspaceID: "workspace", ConversationID: "reuse-answer", TurnID: q.TurnID, Message: "请选择", Schema: differentArrayOrder, WaitOwnerInstance: "runner-4"})
	if err != nil || created.ID == q.ID {
		t.Fatalf("schema array order was ignored: %#v %v", created, err)
	}
}

func TestCreateQuestionDoesNotMergePendingOrIncompleteAnswer(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		setup func(*testing.T, *Store, uq.Question) uq.Question
	}{
		{name: "pending", setup: func(_ *testing.T, _ *Store, q uq.Question) uq.Question { return q }},
		{name: "answered-waiting", setup: func(t *testing.T, s *Store, q uq.Question) uq.Question {
			got, err := s.RespondQuestion(t.Context(), "workspace", "no-reuse-answered-waiting", uq.RespondRequest{QuestionID: q.ID, Action: uq.ActionAccept, Answers: json.RawMessage(`{"choice":"a"}`), ExpectedRevision: q.Revision, IdempotencyKey: "answer-waiting"})
			if err != nil {
				t.Fatal(err)
			}
			return got
		}},
		{name: "declined", setup: func(t *testing.T, s *Store, q uq.Question) uq.Question {
			got, err := s.RespondQuestion(t.Context(), "workspace", "no-reuse-declined", uq.RespondRequest{QuestionID: q.ID, Action: uq.ActionDecline, ExpectedRevision: q.Revision, IdempotencyKey: "decline"})
			if err != nil {
				t.Fatal(err)
			}
			return got
		}},
		{name: "cancelled", setup: func(t *testing.T, s *Store, q uq.Question) uq.Question {
			got, err := s.RespondQuestion(t.Context(), "workspace", "no-reuse-cancelled", uq.RespondRequest{QuestionID: q.ID, Action: uq.ActionCancel, ExpectedRevision: q.Revision, IdempotencyKey: "cancel"})
			if err != nil {
				t.Fatal(err)
			}
			return got
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openTest(t)
			conversation := "no-reuse-" + tc.name
			q := createQuestionFixture(t, s, conversation, nil)
			_ = tc.setup(t, s, q)
			created, err := s.CreateQuestion(t.Context(), uq.CreateRequest{QuestionID: "second-" + tc.name, IdempotencyKey: "second-" + tc.name, WorkspaceID: "workspace", ConversationID: conversation, TurnID: q.TurnID, Message: "请选择", Schema: questionSchema, WaitOwnerInstance: "runner-2"})
			if err != nil || created.ID == q.ID {
				t.Fatalf("unexpected reuse %#v %v", created, err)
			}
		})
	}
}

func TestQuestionDeadlineDoesNotExpirePendingQuestion(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	expires := time.Now().UTC().Add(-time.Minute)
	q := createQuestionFixture(t, s, "race", &expires)
	if !q.ExpiresAt.IsZero() {
		t.Fatalf("new question retained compatibility deadline: %#v", q.ExpiresAt)
	}
	// Simulate a pending row written by the legacy TTL implementation.
	q.ExpiresAt = expires
	if _, err := s.db.Exec(`UPDATE user_questions SET expires_at=?,document=? WHERE id=?`, expires.UnixNano(), encode(q), q.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetQuestion(context.Background(), "workspace", "race", q.ID)
	if err != nil || got.State != uq.StatePending || got.Revision != q.Revision {
		t.Fatalf("expired hint changed question %#v %v", got, err)
	}
	answered, err := s.RespondQuestion(context.Background(), "workspace", "race", uq.RespondRequest{QuestionID: q.ID, Action: uq.ActionAccept, Answers: json.RawMessage(`{"choice":"a"}`), ExpectedRevision: q.Revision, IdempotencyKey: "race-answer"})
	if err != nil || answered.State != uq.StateAnswered {
		t.Fatalf("answer after legacy deadline %#v %v", answered, err)
	}
}

func TestLegacyTimedOutQuestionRestoresOnceWithoutReplayingWait(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	s, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	q := createQuestionFixture(t, s, "legacy-timeout", nil)
	now := time.Now().UTC()
	q.State = uq.StateTimedOut
	q.WaitState = uq.WaitReturned
	q.DeliveryState = uq.DeliveryAccepted
	q.DeliveryTurnID = "old-delivery"
	q.Answers = json.RawMessage(`{"choice":"a"}`)
	q.AnsweredAt = &now
	q.DeliveredAt = &now
	q.ExpiresAt = now.Add(-time.Minute)
	if _, err = s.db.Exec(`UPDATE user_questions SET state=?,wait_state=?,expires_at=?,document=? WHERE id=?`, q.State, q.WaitState, q.ExpiresAt.UnixNano(), encode(q), q.ID); err != nil {
		t.Fatal(err)
	}
	var turnsBefore int
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM turns WHERE conversation=?`, "legacy-timeout").Scan(&turnsBefore); err != nil {
		t.Fatal(err)
	}

	restored, err := s.GetQuestion(context.Background(), "workspace", "legacy-timeout", q.ID)
	if err != nil {
		t.Fatal(err)
	}
	if restored.State != uq.StatePending || restored.WaitState != uq.WaitInterrupted || restored.WaitReason != "legacy_question_timeout_removed" || restored.DeliveryState != uq.DeliveryPending || restored.DeliveryTurnID != "" || len(restored.Answers) != 0 || restored.AnsweredAt != nil || restored.DeliveredAt != nil || !restored.ExpiresAt.IsZero() || restored.Revision != q.Revision+1 {
		t.Fatalf("restored %#v", restored)
	}
	again, err := s.GetQuestion(context.Background(), "workspace", "legacy-timeout", q.ID)
	if err != nil || again.Revision != restored.Revision {
		t.Fatalf("restore was not idempotent %#v %v", again, err)
	}
	answered, err := s.RespondQuestion(context.Background(), "workspace", "legacy-timeout", uq.RespondRequest{QuestionID: restored.ID, Action: uq.ActionAccept, Answers: json.RawMessage(`{"choice":"b"}`), ExpectedRevision: restored.Revision, IdempotencyKey: "legacy-answer"})
	if err != nil || answered.State != uq.StateAnswered || answered.DeliveryState != uq.DeliveryPending {
		t.Fatalf("answer restored question %#v %v", answered, err)
	}
	var turnsAfterAnswer int
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM turns WHERE conversation=?`, "legacy-timeout").Scan(&turnsAfterAnswer); err != nil || turnsAfterAnswer != turnsBefore {
		t.Fatalf("answer created a turn: before=%d after=%d err=%v", turnsBefore, turnsAfterAnswer, err)
	}
	deliveryRequest := fixture("legacy-timeout")
	deliveryRequest.CreateConversation = false
	deliveryRequest.Message.ID = "legacy-timeout-delivery-message"
	deliveryRequest.Message.TurnID = "legacy-timeout-delivery-turn"
	deliveryRequest.Turn.ID = deliveryRequest.Message.TurnID
	deliveryRequest.Turn.MessageID = deliveryRequest.Message.ID
	deliveryTurn, _, err := s.Accept(context.Background(), deliveryRequest, "accept-legacy-delivery")
	if err != nil {
		t.Fatal(err)
	}
	delivered, err := s.DeliverQuestion(context.Background(), "workspace", "legacy-timeout", uq.DeliverRequest{QuestionID: answered.ID, State: uq.DeliveryAccepted, ExpectedRevision: answered.Revision, IdempotencyKey: "legacy-delivery", DeliveryTurnID: deliveryTurn.Turn.ID})
	if err != nil || delivered.DeliveryState != uq.DeliveryAccepted || delivered.DeliveryTurnID != deliveryTurn.Turn.ID {
		t.Fatalf("deliver restored answer %#v %v", delivered, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	persisted, err := s.GetQuestion(context.Background(), "workspace", "legacy-timeout", q.ID)
	if err != nil || persisted.State != uq.StateAnswered || persisted.DeliveryState != uq.DeliveryAccepted || persisted.Revision != delivered.Revision {
		t.Fatalf("restored state did not persist %#v %v", persisted, err)
	}
}

func TestExplicitQuestionTerminalsAreNeverRestored(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, action, state string
		answers             json.RawMessage
	}{
		{name: "answered", action: uq.ActionAccept, state: uq.StateAnswered, answers: json.RawMessage(`{"choice":"a"}`)},
		{name: "declined", action: uq.ActionDecline, state: uq.StateDeclined},
		{name: "cancelled", action: uq.ActionCancel, state: uq.StateCancelled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openTest(t)
			q := createQuestionFixture(t, s, "terminal-"+tc.name, nil)
			terminal, err := s.RespondQuestion(context.Background(), "workspace", "terminal-"+tc.name, uq.RespondRequest{QuestionID: q.ID, Action: tc.action, Answers: tc.answers, ExpectedRevision: q.Revision, IdempotencyKey: "terminal-" + tc.name})
			if err != nil {
				t.Fatal(err)
			}
			got, err := s.GetQuestion(context.Background(), "workspace", "terminal-"+tc.name, q.ID)
			if err != nil || got.State != tc.state || got.Revision != terminal.Revision {
				t.Fatalf("terminal changed %#v %v", got, err)
			}
		})
	}
}

func TestQuestionMalformedSchemaAndCancelInterrupt(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := context.Background()
	accepted, _, err := s.Accept(ctx, fixture("cancel-question"), "accept-cancel")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(ctx, "workspace", "cancel-question", accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	bad := uq.CreateRequest{QuestionID: "bad", IdempotencyKey: "bad", WorkspaceID: "workspace", ConversationID: "cancel-question", TurnID: accepted.Turn.ID, Message: "bad", Schema: json.RawMessage(`{"type":"object","properties":{"nested":{"type":"object"}}}`), WaitOwnerInstance: "runner"}
	if _, err = s.CreateQuestion(ctx, bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("schema %v", err)
	}
	q, err := s.CreateQuestion(ctx, uq.CreateRequest{QuestionID: "good", IdempotencyKey: "good", WorkspaceID: "workspace", ConversationID: "cancel-question", TurnID: accepted.Turn.ID, Message: "good", Schema: questionSchema, WaitOwnerInstance: "runner"})
	if err != nil {
		t.Fatal(err)
	}
	turn, _, err := s.Cancel(ctx, "workspace", "cancel-question", accepted.Turn.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	_ = turn
	got, err := s.GetQuestion(ctx, "workspace", "cancel-question", q.ID)
	if err != nil || got.State != uq.StatePending || got.WaitState != uq.WaitInterrupted {
		t.Fatalf("cancel %#v %v", got, err)
	}
}

func TestMemberQuestionUsesVerifiedExecutionAndParentTurn(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := context.Background()
	accepted, _, err := s.Accept(ctx, fixture("member-question"), "accept-member-question")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(ctx, "workspace", "member-question", accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	member := map[string]any{"id": "reviewer", "userId": "owner", "workspaceId": "workspace", "conversationId": "member-question", "status": "working", "executionId": "member-execution", "_invocationTurnId": accepted.Turn.ID}
	if _, err = s.db.Exec(`INSERT INTO collaboration(id,conversation,kind,revision,document) VALUES(?,?,?,?,?)`, "reviewer", "member-question", "member", 1, encode(member)); err != nil {
		t.Fatal(err)
	}
	request := uq.CreateRequest{QuestionID: "member-q", IdempotencyKey: "member-q", WorkspaceID: "workspace", ConversationID: "member-question", TurnID: "forged", MemberID: "reviewer", Message: "成员问题", Schema: questionSchema, WaitOwnerInstance: "runner"}
	if _, err = s.CreateQuestion(ctx, request); !errors.Is(err, ErrForbidden) {
		t.Fatalf("forged execution %v", err)
	}
	request.TurnID = "member-execution"
	request.IdempotencyKey = "member-q-valid"
	q, err := s.CreateQuestion(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if q.ParentTurnID != accepted.Turn.ID || q.TurnID != "member-execution" {
		t.Fatalf("scope %#v", q)
	}
}

func TestExpiredWaitLeaseInterruptsWaitWithoutCancellingQuestion(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := createQuestionFixture(t, s, "lease", nil)
	past := time.Now().UTC().Add(-time.Minute)
	q.WaitHeartbeatAt = &past
	if _, err := s.db.Exec(`UPDATE user_questions SET document=? WHERE id=?`, encode(q), q.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.ExpireQuestionWaitLeases(context.Background(), time.Now().UTC().Add(-15*time.Second)); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetQuestion(context.Background(), "workspace", "lease", q.ID)
	if err != nil || got.State != uq.StatePending || got.WaitState != uq.WaitInterrupted || got.WaitReason != "wait_lease_expired" {
		t.Fatalf("lease %#v %v", got, err)
	}
	detail, err := s.Detail(context.Background(), "workspace", "lease")
	if err != nil || len(detail.Questions) != 1 || detail.Questions[0].ID != q.ID {
		t.Fatalf("detail %#v %v", detail.Questions, err)
	}
}
