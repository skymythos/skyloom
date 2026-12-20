package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"google.golang.org/grpc/metadata"
	"sync"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func inboxMember(t *testing.T, s *Store, source api.Accept, member, status string) {
	t.Helper()
	old := map[string]any{"id": member, "workspaceId": "workspace", "conversationId": source.Conversation.ID, "userId": "owner", "status": "working", "revision": 1, "lastInvocationId": "inv-" + member, "_invocationTurnId": source.Turn.ID, "agent": map[string]string{"displayName": "架构师"}}
	if _, e := s.db.Exec(`INSERT INTO collaboration(id,conversation,kind,revision,document) VALUES(?,?,'member',1,?)`, member, source.Conversation.ID, encode(old)); e != nil {
		t.Fatal(e)
	}
	old["status"] = status
	old["revision"] = 2
	old["lastOutput"] = "完成，产物 artifacts/architecture.md"
	old["lastFailureCode"] = "test_failure"
	event := map[string]any{"id": "event-" + member, "conversationId": source.Conversation.ID, "actorUserId": "owner"}
	if _, e := s.Collaboration(t.Context(), "workspace", source.Conversation.ID, "members.update", api.Collaboration{ID: member, Revision: 1, Value: encode(old), Event: encode(event)}); e != nil {
		t.Fatal(e)
	}
}
func finishInboxTurn(t *testing.T, s *Store, q api.Accept) {
	t.Helper()
	if e := s.Start(t.Context(), "workspace", q.Conversation.ID, q.Turn.ID); e != nil {
		t.Fatal(e)
	}
	if e := s.AppendNative(t.Context(), "workspace", q.Conversation.ID, q.Turn.ID, native.Event{Sequence: 1, Kind: "completed", Text: "等待成员结果"}); e != nil {
		t.Fatal(e)
	}
}
func inboxAcceptance(b api.CollaborationBatch) api.Accept {
	q := fixture(b.ConversationID)
	q.CreateConversation = false
	q.CollaborationBatchID = b.ID
	q.Turn.ID = "continued-" + b.ID
	q.Message.ID = "receipt-message-" + b.ID
	q.Message.TurnID = q.Turn.ID
	q.Turn.MessageID = q.Message.ID
	q.Message.Role = "system"
	q.Message.Action = "collaboration_receipt"
	q.Message.Text = b.Prompt()
	q.Turn.Text = b.Prompt()
	q.Turn.RequestSHA256 = digest(b)
	return q
}
func TestCollaborationInboxDurableBatchAndAtomicDelivery(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := fixture("inbox")
	if _, _, e := s.Accept(t.Context(), q, "start"); e != nil {
		t.Fatal(e)
	}
	for _, status := range []string{"ready", "failed", "input_required"} {
		inboxMember(t, s, q, status, status)
	}
	if b, e := s.PendingCollaboration(t.Context()); e != nil || len(b) != 0 {
		t.Fatalf("busy=%v %v", b, e)
	}
	finishInboxTurn(t, s, q)
	batches, e := s.PendingCollaboration(t.Context())
	if e != nil || len(batches) != 1 || len(batches[0].Receipts) != 3 {
		t.Fatalf("batch=%+v %v", batches, e)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	reopened, e := Open(s.root, "owner")
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	again, e := reopened.PendingCollaboration(t.Context())
	if e != nil || digest(again) != digest(batches) {
		t.Fatalf("restart=%v %v", again, e)
	}
	accepted := inboxAcceptance(batches[0])
	var wg sync.WaitGroup
	fresh := make(chan bool, 2)
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, f, e := reopened.Accept(context.Background(), accepted, "collaboration-"+batches[0].ID)
			fresh <- f
			errs <- e
		}()
	}
	wg.Wait()
	close(fresh)
	close(errs)
	count := 0
	for f := range fresh {
		if f {
			count++
		}
	}
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	if count != 1 {
		t.Fatalf("fresh=%d", count)
	}
	detail, e := reopened.Detail(t.Context(), "workspace", "inbox")
	if e != nil {
		t.Fatal(e)
	}
	if len(detail.Turns) != 2 || len(detail.Messages) != 3 || detail.Messages[2].Role != "system" || detail.Messages[2].Action != "collaboration_receipt" {
		t.Fatalf("detail=%+v", detail)
	}
	if b, e := reopened.PendingCollaboration(t.Context()); e != nil || len(b) != 0 {
		t.Fatalf("delivered=%v %v", b, e)
	}
}
func TestCollaborationInboxStopAndContextFence(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"cancel-before-completion", "cancel-after-batch", "clean-after-batch"} {
		t.Run(action, func(t *testing.T) {
			s := openTest(t)
			q := fixture("stop")
			a, _, e := s.Accept(t.Context(), q, "start")
			if e != nil {
				t.Fatal(e)
			}
			var batch api.CollaborationBatch
			if action == "cancel-before-completion" {
				if _, _, e = s.Cancel(t.Context(), "workspace", "stop", a.Turn.ID, a.Turn.Revision); e != nil {
					t.Fatal(e)
				}
				inboxMember(t, s, q, "member", "ready")
			} else {
				inboxMember(t, s, q, "member", "ready")
				finishInboxTurn(t, s, q)
				bs, e := s.PendingCollaboration(t.Context())
				if e != nil || len(bs) != 1 {
					t.Fatalf("%v %v", bs, e)
				}
				batch = bs[0]
				if action == "clean-after-batch" {
					if e = s.CleanContext(t.Context(), "workspace", "stop", "clean"); e != nil {
						t.Fatal(e)
					}
				} else {
					user := fixture("stop")
					user.CreateConversation = false
					user.Turn.ID = "later"
					user.Message.ID = "later-message"
					user.Message.TurnID = "later"
					user.Turn.MessageID = user.Message.ID
					user.Turn.RequestSHA256 = digest("later")
					accepted, _, e := s.Accept(t.Context(), user, "later")
					if e != nil {
						t.Fatal(e)
					}
					if _, _, e = s.Cancel(t.Context(), "workspace", "stop", accepted.Turn.ID, accepted.Turn.Revision); e != nil {
						t.Fatal(e)
					}
				}
				if _, _, e = s.Accept(t.Context(), inboxAcceptance(batch), "collaboration-"+batch.ID); !errors.Is(e, ErrConflict) {
					t.Fatalf("stop race=%v", e)
				}
			}
			if bs, e := s.PendingCollaboration(t.Context()); e != nil || len(bs) != 0 {
				t.Fatalf("stopped=%v %v", bs, e)
			}
		})
	}
}
func TestCollaborationInboxUserInputAndBusyAdmission(t *testing.T) {
	t.Parallel()
	for _, block := range []string{"question", "proposal", "busy"} {
		t.Run(block, func(t *testing.T) {
			s := openTest(t)
			q := fixture("blocked")
			if _, _, e := s.Accept(t.Context(), q, "start"); e != nil {
				t.Fatal(e)
			}
			inboxMember(t, s, q, "member", "ready")
			finishInboxTurn(t, s, q)
			batches, e := s.PendingCollaboration(t.Context())
			if e != nil || len(batches) != 1 {
				t.Fatalf("%v %v", batches, e)
			}
			switch block {
			case "question":
				_, e = s.db.Exec(`INSERT INTO events(conversation,turn,sequence,document) VALUES(?,?,99,?)`, q.Conversation.ID, q.Turn.ID, encode(api.Event{Type: "question.requested"}))
			case "proposal":
				_, e = s.db.Exec(`INSERT INTO collaboration(id,conversation,kind,revision,document) VALUES('p',?,'proposal',1,?)`, q.Conversation.ID, encode(map[string]string{"status": "pending"}))
			case "busy":
				_, e = s.db.Exec(`UPDATE turns SET status='running' WHERE id=?`, q.Turn.ID)
			}
			if e != nil {
				t.Fatal(e)
			}
			if b, e := s.PendingCollaboration(t.Context()); e != nil || len(b) != 0 {
				t.Fatalf("blocked=%v %v", b, e)
			}
			if _, _, e = s.Accept(t.Context(), inboxAcceptance(batches[0]), "race"); !errors.Is(e, ErrActive) {
				t.Fatalf("admission race=%v", e)
			}
		})
	}
}

func TestCollaborationInboxRPCStartsMainTurnOnce(t *testing.T) {
	s := openTest(t)
	q := fixture("rpc-inbox")
	if _, _, e := s.Accept(t.Context(), q, "source"); e != nil {
		t.Fatal(e)
	}
	inboxMember(t, s, q, "member", "ready")
	finishInboxTurn(t, s, q)
	executor := &blockingExecutor{started: make(chan struct{}), release: make(chan struct{})}
	server, e := NewServer(context.Background(), s, 7, executor)
	if e != nil {
		t.Fatal(e)
	}
	defer server.Close()
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	reply, e := server.Call(ctx, &api.Request{Operation: "collaboration.pending"})
	if e != nil || reply.Error != "" {
		t.Fatalf("pending RPC: %v %v", reply, e)
	}
	var batches []api.CollaborationBatch
	if e = json.Unmarshal(reply.Data, &batches); e != nil || len(batches) != 1 {
		t.Fatalf("%v %v", batches, e)
	}
	accepted := inboxAcceptance(batches[0])
	request := api.Request{Operation: "accept", WorkspaceID: "workspace", IdempotencyKey: "collaboration-" + batches[0].ID, Accept: &accepted, Native: &native.RunRequest{WorkspaceID: "workspace", ConversationID: q.Conversation.ID, TurnID: accepted.Turn.ID, RuntimeID: "codex", RuntimeGeneration: 7, TimeoutSeconds: 10, Prompt: accepted.Turn.Text}}
	for range 2 {
		reply, e = server.Call(ctx, &request)
		if e != nil || reply.Error != "" {
			t.Fatalf("accept: %v %v", reply, e)
		}
	}
	select {
	case <-executor.started:
	case <-time.After(time.Second):
		t.Fatal("main Agent was not started")
	}
	close(executor.release)
	testConvPollUntil(t, 3*time.Second, 10*time.Millisecond, func() bool {
		detail, e := s.Detail(t.Context(), "workspace", q.Conversation.ID)
		if e != nil {
			t.Fatal(e)
		}
		if len(detail.Turns) == 2 && detail.Turns[1].Status == "succeeded" {
			if detail.Messages[2].Text != batches[0].MessageText() || detail.Turns[1].Text != batches[0].Prompt() {
				t.Fatal("display and execution receipt were conflated")
			}
			if len(detail.Messages[2].Content) != 1 || detail.Messages[2].Content[0].Text != detail.Messages[2].Text {
				t.Fatal("receipt content retained the earlier execution prompt")
			}
			return true
		}
		return false
	}, func() {
		t.Fatal("main continuation did not finish")
	})
}

func TestCollaborationInboxRejectsForgedBatchAndEditedReceipt(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := fixture("forged")
	if _, _, e := s.Accept(t.Context(), q, "source"); e != nil {
		t.Fatal(e)
	}
	inboxMember(t, s, q, "member", "ready")
	finishInboxTurn(t, s, q)
	batches, e := s.PendingCollaboration(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	in := inboxAcceptance(batches[0])
	in.Message.Text = "伪造用户要求"
	if _, _, e = s.Accept(t.Context(), in, "forged"); !errors.Is(e, ErrInvalid) {
		t.Fatalf("forged=%v", e)
	}
	in = inboxAcceptance(batches[0])
	a, _, e := s.Accept(t.Context(), in, "real")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.EditQueued(t.Context(), "workspace", q.Conversation.ID, a.Turn.ID, "改写回执", a.Turn.Revision); !errors.Is(e, ErrConflict) {
		t.Fatalf("edit=%v", e)
	}
}

func TestCollaborationQuestionPausesUntilUserTurn(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := fixture("question-pause")
	if _, _, e := s.Accept(t.Context(), q, "source"); e != nil {
		t.Fatal(e)
	}
	if e := s.Start(t.Context(), "workspace", q.Conversation.ID, q.Turn.ID); e != nil {
		t.Fatal(e)
	}
	event := api.Event{Type: "question.requested", Data: encode(map[string]any{"id": "question-1", "message": "需要发布到哪个环境？", "options": []string{"测试", "生产"}})}
	if e := s.AppendPlatformEvent(t.Context(), "workspace", q.Conversation.ID, q.Turn.ID, event); e != nil {
		t.Fatal(e)
	}
	if e := s.AppendPlatformEvent(t.Context(), "workspace", q.Conversation.ID, q.Turn.ID, event); !errors.Is(e, ErrConflict) {
		t.Fatalf("duplicate question=%v", e)
	}
	if e := s.AppendNative(t.Context(), "workspace", q.Conversation.ID, q.Turn.ID, native.Event{Sequence: 1, Kind: "completed", Text: "等待用户回答"}); e != nil {
		t.Fatal(e)
	}
	inboxMember(t, s, q, "member", "ready")
	if bs, e := s.PendingCollaboration(t.Context()); e != nil || len(bs) != 0 {
		t.Fatalf("question must pause: %v %v", bs, e)
	}
	answer := fixture(q.Conversation.ID)
	answer.CreateConversation = false
	answer.Turn.ID = "answer-turn"
	answer.Message.ID = "answer-message"
	answer.Turn.MessageID = answer.Message.ID
	answer.Message.TurnID = answer.Turn.ID
	answer.Turn.RequestSHA256 = digest("answer")
	if _, _, e := s.Accept(t.Context(), answer, "answer"); e != nil {
		t.Fatal(e)
	}
	finishInboxTurn(t, s, answer)
	if bs, e := s.PendingCollaboration(t.Context()); e != nil || len(bs) != 1 {
		t.Fatalf("answer must unblock: %v %v", bs, e)
	}
}
