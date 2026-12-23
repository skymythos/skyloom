package agentconversation

import (
	"errors"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"testing"
)

// 首次创建和同键恢复必须携带同一读取投影，不能让调用方缓存出两种合同。
func TestThreadCreationReplayHasCanonicalOverview(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	q := threadCreateRequest(p, parent, "canonical")
	first := createThreadFixture(t, s, q)
	replay := createThreadFixture(t, s, q)
	if first.Overview == nil || string(encode(first)) != string(encode(replay)) {
		t.Fatalf("first=%s replay=%s", encode(first), encode(replay))
	}
	q.Operation = "project.thread.lookup"
	result, err := s.ThreadOperation(t.Context(), q)
	if err != nil || string(encode(first)) != string(encode(result)) {
		t.Fatalf("lookup=%s %v", encode(result), err)
	}
}

// 主轮已经结束时，只有绑定的受管派发能恢复投递；返工后旧批次不得再唤醒主会话。
func TestThreadManagedRecoveryAndOldBatchFence(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	source := parentThreadSource(t, s, parent)
	th := bindThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "managed")), 1)
	if err := s.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, source.ID, native.Event{Sequence: 1, Kind: "completed", Text: "主轮结束"}); err != nil {
		t.Fatal(err)
	}
	in := threadAcceptance(t, s, th, "managed-turn")
	in.ThreadSourceTurnID = source.ID
	if _, _, err := s.Accept(t.Context(), in, "ordinary"); !errors.Is(err, ErrConflict) {
		t.Fatalf("ordinary replay=%v", err)
	}
	in.ThreadWorkItemID, in.ThreadOperationRevision = th.WorkItemID, th.OperationRevision
	accepted, _, err := s.Accept(t.Context(), in, "managed")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), th.WorkspaceID, th.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, accepted.Turn.ID, native.Event{Sequence: 1, Kind: "completed", Text: "交付"}); err != nil {
		t.Fatal(err)
	}
	batches, err := s.PendingCollaboration(t.Context())
	if err != nil || len(batches) != 1 {
		t.Fatalf("batches=%+v %v", batches, err)
	}
	th, _ = s.Thread(t.Context(), th.WorkspaceID, th.ID)
	th = bindThreadFixture(t, s, th, 2)
	pending, err := s.PendingCollaboration(t.Context())
	if err != nil || len(pending) != 0 {
		t.Fatalf("old receipt woke=%+v %v", pending, err)
	}
	continuation := fixture("old-batch")
	continuation.Conversation = parent
	continuation.CreateConversation = false
	continuation.Message.ConversationID = parent.ID
	continuation.Turn.ConversationID = parent.ID
	continuation.Message.Role = "system"
	continuation.Message.Action = "collaboration_receipt"
	continuation.Message.Text = batches[0].Prompt()
	continuation.CollaborationBatchID = batches[0].ID
	if _, _, err = s.Accept(t.Context(), continuation, "old-batch"); !errors.Is(err, ErrConflict) {
		t.Fatalf("old batch consumed=%v", err)
	}
	missing := threadAcceptance(t, s, th, "missing-source")
	missing.ThreadSourceTurnID = "missing"
	missing.ThreadWorkItemID = th.WorkItemID
	missing.ThreadOperationRevision = 2
	if _, _, err = s.Accept(t.Context(), missing, "missing-source"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("forged source=%v", err)
	}
}
