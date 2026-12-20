package agentconversation

import (
	"errors"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func userContinuationSnapshot(th api.Thread) *api.ThreadUserContinuation {
	return &api.ThreadUserContinuation{WorkItemID: th.WorkItemID, OperationRevision: th.OperationRevision, RequirementsRevision: th.RequirementsRevision, ExecutionGeneration: th.ExecutionGeneration}
}

func continuationFixture(t *testing.T, complete bool) (*Store, api.Thread) {
	t.Helper()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := bindThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "user-continuation")), 1)
	if complete {
		a, _, err := s.Accept(t.Context(), managedThreadAcceptance(t, s, th, "original"), "original")
		if err != nil {
			t.Fatal(err)
		}
		if err = s.Start(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID); err != nil {
			t.Fatal(err)
		}
		if err = s.FailInterrupted(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID); err != nil {
			t.Fatal(err)
		}
	}
	return s, th
}

func TestThreadUserContinuationAcceptsTerminalGenerationWithoutParentReceipt(t *testing.T) {
	t.Parallel()
	s, th := continuationFixture(t, true)
	in := threadAcceptance(t, s, th, "human")
	if _, _, err := s.Accept(t.Context(), in, "human"); !errors.Is(err, ErrConflict) {
		t.Fatalf("ordinary send=%v", err)
	}
	in.UserThreadContinuation = userContinuationSnapshot(th)
	accepted, created, err := s.Accept(t.Context(), in, "human")
	if err != nil || !created {
		t.Fatalf("continuation=%+v %v %v", accepted, created, err)
	}
	turn := accepted.Turn
	if turn.ThreadSourceTurnID != "" || turn.ThreadWorkItemID != "" || turn.ThreadOperationRevision != 0 || turn.WorkItemID != th.WorkItemID || turn.ExecutionGeneration != th.ExecutionGeneration {
		t.Fatalf("continuation identity=%+v", turn)
	}
	replay, created, err := s.Accept(t.Context(), in, "human")
	if err != nil || created || replay.Turn.ID != turn.ID {
		t.Fatalf("replay=%+v %v %v", replay, created, err)
	}
	ordinary := in
	ordinary.UserThreadContinuation = nil
	if _, _, err = s.Accept(t.Context(), ordinary, "human"); !errors.Is(err, ErrConflict) {
		t.Fatalf("mode changed replay=%v", err)
	}
	changed := *in.UserThreadContinuation
	changed.ExecutionGeneration++
	in.UserThreadContinuation = &changed
	if _, _, err = s.Accept(t.Context(), in, "human"); !errors.Is(err, ErrConflict) {
		t.Fatalf("identity changed replay=%v", err)
	}
	var before, after int
	if err = s.db.QueryRow(`SELECT count(*) FROM collaboration_receipts`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), th.WorkspaceID, th.ID, turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, turn.ID, native.Event{Sequence: 1, Kind: "completed", Text: "continued"}); err != nil {
		t.Fatal(err)
	}
	if err = s.db.QueryRow(`SELECT count(*) FROM collaboration_receipts`).Scan(&after); err != nil || before != after {
		t.Fatalf("parent receipts=%d -> %d %v", before, after, err)
	}
	delivery, err := threadDelivery(t.Context(), s.db, th, "delivery-"+turn.ID)
	if err != nil || delivery.ExecutionStatus != "succeeded" || delivery.ExecutionGeneration != th.ExecutionGeneration {
		t.Fatalf("delivery=%+v %v", delivery, err)
	}
}

func TestThreadUserContinuationRejectsUnexecutedActiveAndChangedGeneration(t *testing.T) {
	t.Parallel()
	s, th := continuationFixture(t, false)
	in := threadAcceptance(t, s, th, "human")
	in.UserThreadContinuation = userContinuationSnapshot(th)
	if _, _, err := s.Accept(t.Context(), in, "unexecuted"); !errors.Is(err, ErrConflict) {
		t.Fatalf("unexecuted=%v", err)
	}
	first, _, err := s.Accept(t.Context(), managedThreadAcceptance(t, s, th, "original"), "original")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Accept(t.Context(), in, "queued"); !errors.Is(err, ErrConflict) {
		t.Fatalf("queued=%v", err)
	}
	if err = s.Start(t.Context(), th.WorkspaceID, th.ID, first.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Accept(t.Context(), in, "running"); !errors.Is(err, ErrConflict) {
		t.Fatalf("running=%v", err)
	}
	if err = s.FailInterrupted(t.Context(), th.WorkspaceID, th.ID, first.Turn.ID); err != nil {
		t.Fatal(err)
	}
	th = bindThreadFixture(t, s, th, 2)
	if _, _, err = s.Accept(t.Context(), in, "stale"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale=%v", err)
	}
	in.UserThreadContinuation = userContinuationSnapshot(th)
	if _, _, err = s.Accept(t.Context(), in, "new-generation-unexecuted"); !errors.Is(err, ErrConflict) {
		t.Fatalf("new unexecuted=%v", err)
	}
}

func TestThreadUserContinuationRejectsMixedAuthority(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"source", "work-item", "operation", "create", "collaboration", "system", "foreign-work", "requirements"} {
		t.Run(name, func(t *testing.T) {
			s, th := continuationFixture(t, true)
			in := threadAcceptance(t, s, th, "mixed")
			in.UserThreadContinuation = userContinuationSnapshot(th)
			switch name {
			case "source":
				in.ThreadSourceTurnID = "source"
			case "work-item":
				in.ThreadWorkItemID = th.WorkItemID
			case "operation":
				in.ThreadOperationRevision = th.OperationRevision
			case "create":
				in.CreateConversation = true
			case "collaboration":
				in.CollaborationBatchID = "batch"
			case "system":
				in.Message.Role = "system"
			case "foreign-work":
				in.UserThreadContinuation.WorkItemID = "other-work"
			case "requirements":
				in.UserThreadContinuation.RequirementsRevision++
			}
			if _, _, err := s.Accept(t.Context(), in, "mixed"); err == nil {
				t.Fatal("mixed authority accepted")
			}
		})
	}
}

func TestThreadUserContinuationRequiresExistingManagedThread(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "unmanaged"))
	in := threadAcceptance(t, s, th, "unmanaged")
	in.UserThreadContinuation = userContinuationSnapshot(th)
	if _, _, err := s.Accept(t.Context(), in, "unmanaged"); !errors.Is(err, ErrConflict) {
		t.Fatalf("unmanaged continuation=%v", err)
	}
	in = fixture(parent.ID)
	in.Conversation, in.CreateConversation = parent, false
	in.UserThreadContinuation = &api.ThreadUserContinuation{WorkItemID: "work", OperationRevision: 1, RequirementsRevision: 1, ExecutionGeneration: 1}
	if _, _, err := s.Accept(t.Context(), in, "main-continuation"); !errors.Is(err, ErrConflict) {
		t.Fatalf("main continuation=%v", err)
	}
}

func TestThreadUserContinuationWaitsForCanceledExecutionToStop(t *testing.T) {
	t.Parallel()
	s, th := continuationFixture(t, false)
	first, _, err := s.Accept(t.Context(), managedThreadAcceptance(t, s, th, "cancel"), "cancel")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), th.WorkspaceID, th.ID, first.Turn.ID); err != nil {
		t.Fatal(err)
	}
	canceled, _, err := s.Cancel(t.Context(), th.WorkspaceID, th.ID, first.Turn.ID, 2)
	if err != nil || canceled.ExecutionStopped {
		t.Fatalf("cancel=%+v %v", canceled, err)
	}
	in := threadAcceptance(t, s, th, "after-cancel")
	in.UserThreadContinuation = userContinuationSnapshot(th)
	if _, _, err = s.Accept(t.Context(), in, "after-cancel"); !errors.Is(err, ErrConflict) {
		t.Fatalf("execution has not stopped: %v", err)
	}
	request := native.RunRequest{WorkspaceID: th.WorkspaceID, ConversationID: th.ID, TurnID: first.Turn.ID}
	if err = s.recordCanceledAfterExit(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	if _, created, err := s.Accept(t.Context(), in, "after-cancel"); err != nil || !created {
		t.Fatalf("stopped continuation: created=%v err=%v", created, err)
	}
}
