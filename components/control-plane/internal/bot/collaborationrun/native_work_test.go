package collaborationrun

import (
	"errors"
	"testing"
)

func TestNativeMainRequirementAcknowledgementAndFrozenDelivery(t *testing.T) {
	h := newHarness(t)
	h.useManaged(true, nil)
	root := h.openFusion("native-main-conv", "native-main-turn")
	target := ExecutionTarget{Kind: TargetPersonalMachine, ID: "native-machine", Generation: 3}
	initial := CoordinatorActivation{ID: "main-native", RootID: root.ID, SessionID: root.ConversationID, InvocationID: "main-inv", NativeTurnID: root.SourceTurnID, Target: target}
	if err := h.repo.BindNativeCoordinator(h.ctx, initial); err != nil {
		t.Fatal(err)
	}
	change, err := h.svc.ApplyWorkChange(h.ctx, h.principal, WorkChangeInput{RootID: root.ID, CommandID: "requirement", SourceKind: WorkChangeMain, ActorUserID: h.principal.SubjectID, ExpectedRequirementRevision: 1, ContentDigest: "new-scope"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.repo.AcknowledgeNativeRequirement(h.ctx, root.ID, "another-turn", change.AppliedRequirementRevision); !errors.Is(err, ErrNotCoordinator) {
		t.Fatalf("another Main received authority: %v", err)
	}
	if err := h.repo.AcknowledgeNativeRequirement(h.ctx, root.ID, root.SourceTurnID, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.RecordDelivery(h.ctx, h.principal, DeliveryInput{RootID: root.ID, ExpectedRequirementRevision: 1, ArtifactDigest: "old"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale output promoted: %v", err)
	}
	if _, err := h.svc.RecordDelivery(h.ctx, h.principal, DeliveryInput{RootID: root.ID, ExpectedRequirementRevision: 2, ArtifactDigest: "exact-artifact", Tested: false}); err != nil {
		t.Fatal(err)
	}
	d, err := h.repo.CurrentDelivery(h.ctx, root.ID)
	if err != nil || d.ArtifactDigest != "exact-artifact" || d.Tested {
		t.Fatalf("delivery=%+v %v", d, err)
	}
	if err := h.repo.CompleteCoordinator(h.ctx, initial.ID); err != nil {
		t.Fatal(err)
	}
	// 另一条真实人类回合可以绑定同一 Work，但同一原生回合不能换目标。
	next := initial
	next.ID = "next-main"
	next.InvocationID = "next-inv"
	next.NativeTurnID = "next-turn"
	if err := h.repo.BindNativeCoordinator(h.ctx, next); err != nil {
		t.Fatal(err)
	}
	next.Target.Generation++
	if err := h.repo.BindNativeCoordinator(h.ctx, next); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("Main changed original target: %v", err)
	}
}

func TestPreparedReplacementIsJoinedAtomicallyAndHelpCannotCreateExecution(t *testing.T) {
	h := newHarness(t)
	h.useManaged(true, nil)
	root := h.openFusion("replace-native", "replace-source")
	old := h.addTarget("ws-1", root.ConversationID, "sess-dev", "agent-dev")
	e, err := h.svc.BeginEnrollment(h.ctx, h.principal, EnrollmentInput{RootID: root.ID, CommandID: "old", AgentID: old.AgentID, ReleaseID: old.ReleaseID, ReleaseDigest: old.ReleaseDigest})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.svc.PrepareEnrollment(h.ctx, h.principal, PrepareEnrollmentInput{RootID: root.ID, CommandID: e.CommandID, SessionID: old.SessionID}); err != nil {
		t.Fatal(err)
	}
	if _, err = h.svc.JoinEnrollment(h.ctx, h.principal, JoinEnrollmentInput{RootID: root.ID, CommandID: e.CommandID, ExpectedSetRevision: h.root(root.ID).ParticipantSetRevision, Participant: old}); err != nil {
		t.Fatal(err)
	}
	d := h.dispatch(h.root(root.ID), "help-inv", old.SessionID)
	if err := h.repo.RecordMemberHelp(h.ctx, root.ID, d.ID, "outsider", "help", "digest"); !errors.Is(err, ErrTargetMismatch) {
		t.Fatalf("outsider help=%v", err)
	}
	if err := h.repo.RecordMemberHelp(h.ctx, root.ID, d.ID, old.SessionID, "help", "digest"); err != nil {
		t.Fatal(err)
	}
	if err := h.repo.RecordMemberHelp(h.ctx, root.ID, d.ID, old.SessionID, "help", "different"); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("help overwrite=%v", err)
	}
	if _, err = h.svc.RetireMember(h.ctx, h.principal, root.ID, old.SessionID, h.root(root.ID).ParticipantSetRevision); err != nil {
		t.Fatal(err)
	}
	next := old
	next.SessionID = "new-session"
	next.ProfileDigest = "new-profile"
	e, err = h.svc.BeginEnrollment(h.ctx, h.principal, EnrollmentInput{RootID: root.ID, CommandID: "replacement", ReplacementOf: old.SessionID, AgentID: next.AgentID, ReleaseID: next.ReleaseID, ReleaseDigest: next.ReleaseDigest, ProfileDigest: next.ProfileDigest})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.svc.PrepareEnrollment(h.ctx, h.principal, PrepareEnrollmentInput{RootID: root.ID, CommandID: e.CommandID, SessionID: next.SessionID}); err != nil {
		t.Fatal(err)
	}
	input := ReplacementInput{RootID: root.ID, OldSessionID: old.SessionID, ExpectedSetRevision: h.root(root.ID).ParticipantSetRevision, Replacement: next, EnrollmentCommandID: e.CommandID}
	if _, err = h.svc.CompleteReplacement(h.ctx, h.principal, input); !errors.Is(err, ErrConflict) {
		t.Fatalf("in-flight binding was replaced: %v", err)
	}
	if _, err = h.svc.Complete(h.ctx, d.ID, d.Fence, evidence(DelegationSucceeded, "help-done", knownUsage(1, 1))); err != nil {
		t.Fatal(err)
	}
	replaced, err := h.svc.CompleteReplacement(h.ctx, h.principal, input)
	if err != nil || replaced.BindingRevision != 2 {
		t.Fatalf("replacement=%+v %v", replaced, err)
	}
	saved, err := h.repo.GetEnrollment(h.ctx, root.ID, e.CommandID)
	if err != nil || saved.State != EnrollmentJoined {
		t.Fatalf("pending preparation was not consumed: %+v %v", saved, err)
	}
	if _, err = h.svc.CompleteReplacement(h.ctx, h.principal, input); err != nil {
		t.Fatalf("lost reply changed replacement: %v", err)
	}
	all, err := h.repo.ListParticipants(h.ctx, root.ID)
	if err != nil || len(all) != 2 {
		t.Fatalf("history lost: %+v %v", all, err)
	}
}
