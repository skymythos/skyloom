package collaborationrun

import (
	"errors"
	"testing"
	"time"
)

func TestPausedRootRetainsContinuationAndFencesOldPermit(t *testing.T) {
	h, root, parent := coordinatorFixture(t)
	permit := coordinatorPermit(t, h, root, parent)
	root = h.root(root.ID)
	paused, err := h.repo.SetPaused(h.ctx, root.ID, h.principal.SubjectID, root.Revision, true)
	if err != nil || paused.State != RootPaused {
		t.Fatalf("pause: %+v %v", paused, err)
	}
	if _, err = h.repo.EnqueueCoordinator(h.ctx, permit); !errors.Is(err, ErrRootNotActive) {
		t.Fatalf("paused start: %v", err)
	}
	if _, err = h.svc.RegisterContinuation(h.ctx, h.principal, root.ID, permit.ID, []string{"child-result"}); !errors.Is(err, ErrRootNotActive) {
		t.Fatalf("paused replay: %v", err)
	}
	h.clock.Advance(2 * testLease)
	claims, err := h.repo.ClaimContinuations(h.ctx, "recovery", time.Minute, 10)
	if err != nil || len(claims) != 0 {
		t.Fatalf("paused claimed: %+v %v", claims, err)
	}
	c, err := h.repo.GetContinuation(h.ctx, permit.ID)
	if err != nil || c.State != ContinuationSubmitting {
		t.Fatalf("pause lost result: %+v %v", c, err)
	}
	if _, err = h.repo.SetPaused(h.ctx, root.ID, h.principal.SubjectID, root.Revision, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale resume: %v", err)
	}
	if _, err = h.repo.SetPaused(h.ctx, root.ID, "other", paused.Revision, false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("foreign resume: %v", err)
	}
	if _, err = h.repo.SetPaused(h.ctx, root.ID, h.principal.SubjectID, paused.Revision, false); err != nil {
		t.Fatal(err)
	}
	claims, err = h.repo.ClaimContinuations(h.ctx, "recovery", time.Minute, 10)
	if err != nil || len(claims) != 1 {
		t.Fatalf("resume lost result: %+v %v", claims, err)
	}
	fresh, err := h.repo.ContinuationPermit(h.ctx, permit.ID, claims[0].Continuation.Fence)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.repo.EnqueueCoordinator(h.ctx, permit); err == nil {
		t.Fatal("old permit accepted")
	}
	next, err := h.repo.EnqueueCoordinator(h.ctx, fresh)
	if err != nil {
		t.Fatal(err)
	}
	root = h.root(root.ID)
	if _, err = h.repo.SetPaused(h.ctx, root.ID, h.principal.SubjectID, root.Revision, true); err != nil {
		t.Fatal(err)
	}
	if _, err = h.repo.BeginCoordinator(h.ctx, next.ID); !errors.Is(err, ErrRootNotActive) {
		t.Fatalf("queued start during pause: %v", err)
	}
	stopped, _, err := h.repo.RequestStop(h.ctx, root.ID, StopCancel, "owner_requested")
	if err != nil || stopped.State != RootCancelling {
		t.Fatalf("paused cancel: %+v %v", stopped, err)
	}
	if err = h.repo.SuppressCoordinator(h.ctx, next.ID); err != nil {
		t.Fatal(err)
	}
	if h.root(root.ID).State != RootCancelled {
		t.Fatal("cancel did not drain")
	}
	if _, err = h.repo.SetPaused(h.ctx, root.ID, h.principal.SubjectID, h.root(root.ID).Revision, false); !errors.Is(err, ErrRootNotActive) {
		t.Fatalf("terminal revived: %v", err)
	}
	status, err := h.repo.ListStatus(h.ctx, root.OwnerUserID, root.WorkspaceID, root.ConversationID)
	if err != nil || len(status) != 1 || len(status[0].Delegations) != 1 || len(status[0].Events) == 0 {
		t.Fatalf("status: %+v %v", status, err)
	}
	foreign, err := h.repo.ListStatus(h.ctx, "other", root.WorkspaceID, root.ConversationID)
	if err != nil || len(foreign) != 0 {
		t.Fatalf("foreign status: %+v %v", foreign, err)
	}
}

func TestPauseKeepsRunningChildAndExclusiveRoot(t *testing.T) {
	h, root, _ := coordinatorFixture(t)
	d := h.dispatch(root, "in-flight", "sess-a")
	root = h.root(root.ID)
	paused, err := h.repo.SetPaused(h.ctx, root.ID, h.principal.SubjectID, root.Revision, true)
	if err != nil {
		t.Fatal(err)
	}
	if paused.ActiveCount != 1 {
		t.Fatal("pause freed running slot")
	}
	d, err = h.repo.GetDelegation(h.ctx, d.ID)
	if err != nil || d.CancelRequestedAt != nil {
		t.Fatalf("pause canceled process: %+v %v", d, err)
	}
	_, err = h.svc.OpenRoot(h.ctx, h.principal, OpenRootRequest{Proof: RootProofRequest{Source: SourceWebTurn, WorkspaceID: root.WorkspaceID, ConversationID: root.ConversationID, TurnID: "new-human"}, SessionIDs: []string{"sess-a"}})
	if !errors.Is(err, ErrRootExists) {
		t.Fatalf("paused root replaced: %v", err)
	}
	if _, err = h.svc.Complete(h.ctx, d.ID, d.Fence, evidence(DelegationSucceeded, "real-exit", Usage{})); err != nil {
		t.Fatal(err)
	}
	if got := h.root(root.ID); got.State != RootPaused || got.ActiveCount != 0 {
		t.Fatalf("completion revived root: %+v", got)
	}
}
