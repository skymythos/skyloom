package collaborationrun

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type managedRoleFake struct {
	ok  bool
	err error
}

func (f managedRoleFake) IsFusionManagedRole(context.Context, identity.Principal, string, string, string) (bool, error) {
	return f.ok, f.err
}

func (h *harness) useManaged(ok bool, err error) {
	h.svc.managed = managedRoleFake{ok: ok, err: err}
}

func (h *harness) openFusion(convID, turnID string) Root {
	h.t.Helper()
	root, err := h.svc.OpenRoot(h.ctx, h.principal, OpenRootRequest{
		Proof:                RootProofRequest{Source: SourceWebTurn, WorkspaceID: "ws-1", ConversationID: convID, TurnID: turnID},
		ContractVersion:      ContractFusionBot,
		CoordinatorSessionID: convID,
	})
	if err != nil {
		h.t.Fatalf("open fusion root: %v", err)
	}
	return root
}

func TestFusionContractHelpers(t *testing.T) {
	if err := RejectNonHumanSender("human"); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"bot", "self", "unknown", ""} {
		if !errors.Is(RejectNonHumanSender(kind), ErrForbidden) {
			t.Fatalf("%q was accepted as a human sender", kind)
		}
	}
	state, err := ParticipationState(PresenceObservation{})
	if err != nil || state != "internal" {
		t.Fatalf("missing bot = %s %v", state, err)
	}
	state, err = ParticipationState(PresenceObservation{HasBot: true, Unknown: true, InChat: true})
	if err != nil || state != "joining" {
		t.Fatalf("unknown presence = %s %v", state, err)
	}
	state, err = ParticipationState(PresenceObservation{HasBot: true, Forbidden: true})
	if err != nil || state != "action_required" {
		t.Fatalf("forbidden presence = %s %v", state, err)
	}
	retired := Participant{SessionID: "old", MembershipState: MembershipRetired}
	active := Participant{SessionID: "new", MembershipState: MembershipActive}
	got := CurrentAuthorityParticipants([]Participant{retired, active})
	if len(got) != 1 || got[0].SessionID != "new" {
		t.Fatalf("authority set = %+v", got)
	}
}

func TestFusionRootAllowsZeroMembers(t *testing.T) {
	h := newHarness(t)
	if _, err := h.svc.OpenRoot(h.ctx, h.principal, OpenRootRequest{Proof: RootProofRequest{Source: SourceWebTurn, WorkspaceID: "ws-1", ConversationID: "conv-legacy", TurnID: "turn-legacy"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("legacy zero-member root: %v", err)
	}
	root := h.openFusion("conv-led", "turn-led")
	if root.ContractVersion != ContractFusionBot || root.CoordinatorID != FusionBotAgentID || root.CoordinatorSessionID != "conv-led" || root.RequirementRevision != 1 {
		t.Fatalf("fusion root = %+v", root)
	}
	if n := h.count(`SELECT count(*) FROM collaboration_participants WHERE root_id=$1`, root.ID); n != 0 {
		t.Fatalf("main was stored as a professional member: %d", n)
	}
	if err := h.repo.Migrate(h.ctx); err != nil {
		t.Fatalf("repeat migration: %v", err)
	}
	replay := h.openFusion("conv-led", "turn-led")
	if replay.ID != root.ID {
		t.Fatalf("replay id = %s", replay.ID)
	}
}

func TestFusionRootRejectsNonMainAndForgedSession(t *testing.T) {
	h := newHarness(t)
	legacy := h.openRoot("conv-legacy-coord", "turn-legacy-coord")
	if legacy.ContractVersion != ContractLegacy || legacy.CoordinatorID != "coord-agent" || legacy.CoordinatorSessionID != "" {
		t.Fatalf("legacy coordinator changed: %+v", legacy)
	}
	h.auth.fusionMain = false
	_, err := h.svc.OpenRoot(h.ctx, h.principal, OpenRootRequest{
		Proof:                RootProofRequest{Source: SourceWebTurn, WorkspaceID: "ws-1", ConversationID: "conv-role", TurnID: "turn-role"},
		ContractVersion:      ContractFusionBot,
		CoordinatorSessionID: "conv-role",
	})
	if !errors.Is(err, ErrRootAuthorityRejected) {
		t.Fatalf("professional role opened a fusion root: %v", err)
	}
	h.auth.fusionMain = true
	_, err = h.svc.OpenRoot(h.ctx, h.principal, OpenRootRequest{
		Proof:                RootProofRequest{Source: SourceWebTurn, WorkspaceID: "ws-1", ConversationID: "conv-main", TurnID: "turn-main"},
		ContractVersion:      ContractFusionBot,
		CoordinatorSessionID: "forged-session",
	})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("forged coordinator session: %v", err)
	}
	root, err := h.svc.OpenRoot(h.ctx, h.principal, OpenRootRequest{
		Proof:                RootProofRequest{Source: SourceWebTurn, WorkspaceID: "ws-1", ConversationID: "conv-main", TurnID: "turn-main"},
		ContractVersion:      ContractFusionBot,
		CoordinatorSessionID: "conv-main",
	})
	if err != nil || root.CoordinatorID != FusionBotAgentID || root.CoordinatorSessionID != "conv-main" {
		t.Fatalf("zero-member main = %+v %v", root, err)
	}
	if n := h.count(`SELECT count(*) FROM collaboration_participants WHERE root_id=$1`, root.ID); n != 0 {
		t.Fatalf("main stored as a professional member: %d", n)
	}
}

func TestEnrollmentBlocksFinishUntilDelivery(t *testing.T) {
	h := newHarness(t)
	h.useManaged(true, nil)
	root := h.openFusion("conv-enroll", "turn-enroll")
	if _, err := h.svc.FinishRoot(h.ctx, h.principal, root.ID, RootCompleted); !errors.Is(err, ErrDeliveryRequired) {
		t.Fatalf("finish without delivery: %v", err)
	}
	member := h.addTarget("ws-1", "conv-enroll", "sess-dev", "agent-dev")
	member.ProfileDigest = "profile-dev"
	h.targets.edit("sess-dev", func(p *Participant) { p.ProfileDigest = "profile-dev" })
	enroll := EnrollmentInput{RootID: root.ID, CommandID: "enroll-dev", AgentID: member.AgentID, ReleaseID: member.ReleaseID, ReleaseDigest: member.ReleaseDigest, ProfileDigest: member.ProfileDigest, Assign: true}
	if _, err := h.svc.BeginEnrollment(h.ctx, h.principal, enroll); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.FinishRoot(h.ctx, h.principal, root.ID, RootCompleted); !errors.Is(err, ErrConflict) {
		t.Fatalf("preparing enrollment allowed finish: %v", err)
	}
	if _, err := h.svc.PrepareEnrollment(h.ctx, h.principal, PrepareEnrollmentInput{RootID: root.ID, CommandID: enroll.CommandID, SessionID: member.SessionID}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.FinishRoot(h.ctx, h.principal, root.ID, RootCompleted); !errors.Is(err, ErrConflict) {
		t.Fatalf("prepared enrollment allowed finish: %v", err)
	}
	current := h.root(root.ID)
	joined, err := h.svc.JoinEnrollment(h.ctx, h.principal, JoinEnrollmentInput{RootID: root.ID, CommandID: enroll.CommandID, ExpectedSetRevision: current.ParticipantSetRevision, Participant: member})
	if err != nil || joined.State != EnrollmentJoined || joined.DispatchState != DispatchPending {
		t.Fatalf("join = %+v %v", joined, err)
	}
	admission := h.admit(h.root(root.ID), "inv-dev", member.SessionID)
	var requirement, binding int64
	if err := h.pool.QueryRow(h.ctx, `SELECT requirement_revision, binding_revision FROM collaboration_delegations WHERE id=$1`, admission.Delegation.ID).Scan(&requirement, &binding); err != nil || requirement != 1 || binding != 1 {
		t.Fatalf("delegation version = %d %d %v", requirement, binding, err)
	}
	var dispatch string
	if err := h.pool.QueryRow(h.ctx, `SELECT dispatch_state FROM collaboration_enrollment_intents WHERE root_id=$1 AND command_id=$2`, root.ID, enroll.CommandID).Scan(&dispatch); err != nil || dispatch != DispatchAdmitted {
		t.Fatalf("dispatch after admit = %s %v", dispatch, err)
	}
	if _, err := h.svc.FinishRoot(h.ctx, h.principal, root.ID, RootCompleted); !errors.Is(err, ErrConflict) {
		t.Fatalf("running delegation finished the root: %v", err)
	}
	running := h.dispatch(h.root(root.ID), "inv-dev", member.SessionID)
	if _, err := h.svc.Complete(h.ctx, running.ID, running.Fence, evidence(DelegationSucceeded, "done-dev", knownUsage(10, 10))); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.FinishRoot(h.ctx, h.principal, root.ID, RootCompleted); !errors.Is(err, ErrConflict) {
		t.Fatalf("pending main notice finished the root: %v", err)
	}
	if err := h.svc.HandleWorkNotices(h.ctx, h.principal, root.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.RecordDelivery(h.ctx, h.principal, DeliveryInput{RootID: root.ID, ArtifactDigest: "artifact-dev", Tested: false, EvidenceNote: "review not run"}); err != nil {
		t.Fatal(err)
	}
	finished, err := h.svc.FinishRoot(h.ctx, h.principal, root.ID, RootCompleted)
	if err != nil || finished.State != RootCompleted {
		t.Fatalf("finish = %+v %v", finished, err)
	}
	if _, err := h.svc.BeginEnrollment(h.ctx, h.principal, enroll); !errors.Is(err, ErrRootNotActive) {
		t.Fatalf("terminal root accepted enrollment: %v", err)
	}
}

func TestEnrollmentWaitsOnRootLock(t *testing.T) {
	h := newHarness(t)
	h.useManaged(true, nil)
	root := h.openFusion("conv-lock", "turn-lock")
	release := h.holdRoot(root.ID)
	err := h.blockedCall(release, func() {}, func() error {
		_, err := h.svc.BeginEnrollment(h.ctx, h.principal, EnrollmentInput{RootID: root.ID, CommandID: "enroll-lock", AgentID: "agent-dev", ReleaseID: "rel-agent-dev", ReleaseDigest: "digest-agent-dev", Assign: true})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.FinishRoot(h.ctx, h.principal, root.ID, RootCompleted); !errors.Is(err, ErrConflict) {
		t.Fatalf("locked enrollment was lost: %v", err)
	}
	if h.root(root.ID).State != RootActive {
		t.Fatal("root finished while enrollment was pending")
	}
}

func TestWorkChangeStalesOldReview(t *testing.T) {
	h := newHarness(t)
	h.useManaged(true, nil)
	root := h.openFusion("conv-change", "turn-change")
	member := h.addTarget("ws-1", "conv-change", "sess-dev", "agent-dev")
	if _, err := h.svc.BeginEnrollment(h.ctx, h.principal, EnrollmentInput{RootID: root.ID, CommandID: "enroll-1", AgentID: member.AgentID, ReleaseID: member.ReleaseID, ReleaseDigest: member.ReleaseDigest}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.PrepareEnrollment(h.ctx, h.principal, PrepareEnrollmentInput{RootID: root.ID, CommandID: "enroll-1", SessionID: member.SessionID}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.JoinEnrollment(h.ctx, h.principal, JoinEnrollmentInput{RootID: root.ID, CommandID: "enroll-1", ExpectedSetRevision: h.root(root.ID).ParticipantSetRevision, Participant: member}); err != nil {
		t.Fatal(err)
	}
	admission := h.admit(root, "inv-review", member.SessionID)
	first, err := h.svc.RecordReview(h.ctx, h.principal, ReviewInput{RootID: root.ID, DelegationID: admission.Delegation.ID, RequirementRevision: 1, ArtifactDigest: "artifact-v1", CommitSHA: "abc", Conclusion: "pass", Tested: false})
	if err != nil || first.CurrentValidity != ReviewCurrent {
		t.Fatalf("review = %+v %v", first, err)
	}
	changed, err := h.svc.ApplyWorkChange(h.ctx, h.principal, WorkChangeInput{RootID: root.ID, CommandID: "change-amount", SourceKind: WorkChangeHuman, ActorUserID: h.principal.SubjectID, TargetSessionID: member.SessionID, ExpectedRequirementRevision: 1, ContentDigest: "add-amount"})
	if err != nil || changed.AppliedRequirementRevision != 2 {
		t.Fatalf("change = %+v %v", changed, err)
	}
	var validity string
	if err := h.pool.QueryRow(h.ctx, `SELECT current_validity FROM collaboration_review_receipts WHERE id=$1`, first.ID).Scan(&validity); err != nil || validity != ReviewStale {
		t.Fatalf("old review validity = %s %v", validity, err)
	}
	if _, err := h.svc.RecordDelivery(h.ctx, h.principal, DeliveryInput{RootID: root.ID, ArtifactDigest: "artifact-v1", ReviewReceiptID: first.ID}); !errors.Is(err, ErrDeliveryRequired) {
		t.Fatalf("stale review was accepted: %v", err)
	}
	second, err := h.svc.RecordReview(h.ctx, h.principal, ReviewInput{RootID: root.ID, DelegationID: admission.Delegation.ID, RequirementRevision: 2, ArtifactDigest: "artifact-v2", Conclusion: "pass", Tested: true, EvidenceRef: "go-test"})
	if err != nil || second.CurrentValidity != ReviewCurrent || !second.Tested {
		t.Fatalf("current review = %+v %v", second, err)
	}
	if _, err := h.svc.RecordDelivery(h.ctx, h.principal, DeliveryInput{RootID: root.ID, ArtifactDigest: "artifact-v2", ReviewReceiptID: second.ID, Tested: true}); err != nil {
		t.Fatal(err)
	}
}

func TestReplacementWaitsForRealStop(t *testing.T) {
	h := newHarness(t)
	h.useManaged(true, nil)
	root := h.openFusion("conv-replace", "turn-replace")
	old := h.addTarget("ws-1", "conv-replace", "sess-old", "agent-dev")
	if _, err := h.svc.BeginEnrollment(h.ctx, h.principal, EnrollmentInput{RootID: root.ID, CommandID: "enroll-old", AgentID: old.AgentID, ReleaseID: old.ReleaseID, ReleaseDigest: old.ReleaseDigest, Assign: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.PrepareEnrollment(h.ctx, h.principal, PrepareEnrollmentInput{RootID: root.ID, CommandID: "enroll-old", SessionID: old.SessionID}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.JoinEnrollment(h.ctx, h.principal, JoinEnrollmentInput{RootID: root.ID, CommandID: "enroll-old", ExpectedSetRevision: h.root(root.ID).ParticipantSetRevision, Participant: old}); err != nil {
		t.Fatal(err)
	}
	running := h.dispatch(root, "inv-old", old.SessionID)
	retired, err := h.svc.RetireMember(h.ctx, h.principal, root.ID, old.SessionID, h.root(root.ID).ParticipantSetRevision)
	if err != nil || retired.MembershipState != MembershipRetiring {
		t.Fatalf("retire = %+v %v", retired, err)
	}
	if _, err := h.svc.Admit(h.ctx, h.principal, h.admitReq(root, "inv-new", old.SessionID)); !errors.Is(err, ErrMembershipNotActive) {
		t.Fatalf("retiring member accepted work: %v", err)
	}
	replacement := h.addTarget("ws-1", "conv-replace", "sess-new", "agent-dev")
	if _, err := h.svc.CompleteReplacement(h.ctx, h.principal, ReplacementInput{RootID: root.ID, OldSessionID: old.SessionID, ExpectedSetRevision: h.root(root.ID).ParticipantSetRevision, Replacement: replacement}); !errors.Is(err, ErrConflict) {
		t.Fatalf("running member was replaced: %v", err)
	}
	if _, err := h.svc.Complete(h.ctx, running.ID, running.Fence, evidence(DelegationSucceeded, "old-done", knownUsage(1, 1))); err != nil {
		t.Fatal(err)
	}
	switched, err := h.svc.CompleteReplacement(h.ctx, h.principal, ReplacementInput{RootID: root.ID, OldSessionID: old.SessionID, ExpectedSetRevision: h.root(root.ID).ParticipantSetRevision, Replacement: replacement})
	if err != nil || switched.MembershipState != MembershipActive || switched.SessionID != "sess-new" {
		t.Fatalf("replacement = %+v %v", switched, err)
	}
	var oldState string
	if err := h.pool.QueryRow(h.ctx, `SELECT membership_state FROM collaboration_participants WHERE root_id=$1 AND session_id=$2`, root.ID, old.SessionID).Scan(&oldState); err != nil || oldState != MembershipRetired {
		t.Fatalf("old membership = %s %v", oldState, err)
	}
	if h.root(root.ID).State != RootActive {
		t.Fatal("replacement revoked the root")
	}
}

func TestProfileRouteReceipt(t *testing.T) {
	h := newHarness(t)
	h.useManaged(false, nil)
	root := h.openFusion("conv-route", "turn-route")
	blocked, err := h.svc.BeginEnrollment(h.ctx, h.principal, EnrollmentInput{RootID: root.ID, CommandID: "external", AgentID: "agent-ext", ReleaseID: "rel-ext", ReleaseDigest: "digest-ext", Assign: true})
	if !errors.Is(err, ErrExternalRoleExcluded) || blocked.State != EnrollmentBlocked {
		t.Fatalf("external role = %+v %v", blocked, err)
	}
	if _, err := h.svc.RecordDelivery(h.ctx, h.principal, DeliveryInput{RootID: root.ID, ArtifactDigest: "solo", Tested: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.FinishRoot(h.ctx, h.principal, root.ID, RootCompleted); err != nil {
		t.Fatalf("blocked external enrollment prevented finish: %v", err)
	}

	h.useManaged(true, nil)
	alice := h.openFusion("conv-alice", "turn-alice")
	other := identity.Principal{SubjectID: "user-2"}
	bob, err := h.svc.OpenRoot(h.ctx, other, OpenRootRequest{Proof: RootProofRequest{Source: SourceWebTurn, WorkspaceID: "ws-1", ConversationID: "conv-bob", TurnID: "turn-bob"}, ContractVersion: ContractFusionBot, CoordinatorSessionID: "conv-bob"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.ResolveOwnerWork(h.ctx, other, WorkRouteQuery{OwnerUserID: other.SubjectID, WorkspaceID: "ws-1", ConversationID: "conv-bob", RootID: alice.ID}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-user root: %v", err)
	}
	found, err := h.svc.ResolveOwnerWork(h.ctx, h.principal, WorkRouteQuery{OwnerUserID: h.principal.SubjectID, WorkspaceID: "ws-1", ConversationID: "conv-alice"})
	if err != nil || found.ID != alice.ID {
		t.Fatalf("alice route = %+v %v", found, err)
	}
	foundBob, err := h.svc.ResolveOwnerWork(h.ctx, other, WorkRouteQuery{OwnerUserID: other.SubjectID, WorkspaceID: "ws-1", ConversationID: "conv-bob"})
	if err != nil || foundBob.ID != bob.ID {
		t.Fatalf("bob route = %+v %v", foundBob, err)
	}

	goRef := CapabilityRef{Kind: "skill", Name: "go", Version: "1.0.0", Digest: "sha256:" + strings.Repeat("a", 64)}
	javaRef := CapabilityRef{Kind: "skill", Name: "java", Version: "1.0.0", Digest: "sha256:" + strings.Repeat("b", 64)}
	if _, err := h.svc.SaveRoleProfile(h.ctx, h.principal, RoleUseProfile{OwnerUserID: h.principal.SubjectID, OrganizationID: "org-1", WorkspaceID: "ws-1", AgentID: "agent-dev", ReleaseID: "rel-dev", CapabilityDigest: "go-skill", CapabilityRefs: []CapabilityRef{goRef}, ConnectionRef: "conn-alice"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("client digest was stored: %v", err)
	}
	aliceProfile, err := h.svc.SaveRoleProfile(h.ctx, h.principal, RoleUseProfile{OwnerUserID: h.principal.SubjectID, OrganizationID: "org-1", WorkspaceID: "ws-1", AgentID: "agent-dev", ReleaseID: "rel-dev", CapabilityRefs: []CapabilityRef{goRef}, ConnectionRef: "conn-alice"})
	if err != nil {
		t.Fatal(err)
	}
	bobProfile, err := h.svc.SaveRoleProfile(h.ctx, other, RoleUseProfile{OwnerUserID: other.SubjectID, OrganizationID: "org-1", WorkspaceID: "ws-1", AgentID: "agent-dev", ReleaseID: "rel-dev", CapabilityRefs: []CapabilityRef{javaRef}, ConnectionRef: "conn-bob"})
	if err != nil {
		t.Fatal(err)
	}
	if aliceProfile.CapabilityDigest != DigestCapabilityRefs([]CapabilityRef{goRef}) || aliceProfile.CapabilityDigest == bobProfile.CapabilityDigest || aliceProfile.ConnectionRef == bobProfile.ConnectionRef {
		t.Fatalf("profiles were shared: %+v %+v", aliceProfile, bobProfile)
	}
	resolved, err := h.svc.ResolveRoleProfile(h.ctx, h.principal, ProfileQuery{OwnerUserID: h.principal.SubjectID, WorkspaceID: "ws-1", AgentID: "agent-dev"})
	if err != nil || resolved.Profile.CapabilityDigest != aliceProfile.CapabilityDigest || resolved.Source != "workspace" {
		t.Fatalf("resolve = %+v %v", resolved, err)
	}
	var secretColumns int
	if err := h.pool.QueryRow(h.ctx, `SELECT count(*) FROM information_schema.columns WHERE table_name='role_use_profiles' AND column_name IN ('secret', 'token', 'password', 'credential')`).Scan(&secretColumns); err != nil || secretColumns != 0 {
		t.Fatalf("profile stored secrets: %d %v", secretColumns, err)
	}

	internal, err := ParticipationState(PresenceObservation{})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := h.svc.SaveParticipation(h.ctx, h.principal, ChannelParticipation{RootID: alice.ID, Provider: "feishu", InstallationKey: "install-a", ConnectionID: "conn-a", ExternalBotID: "bot-dev", ExternalChatID: "chat-a", ExternalThreadID: "thread-a", BindingGeneration: 1, State: internal})
	if err != nil || saved.State != "internal" {
		t.Fatalf("participation = %+v %v", saved, err)
	}
	query := ChannelRouteQuery{OwnerUserID: h.principal.SubjectID, Provider: "feishu", InstallationKey: "install-a", ConnectionID: "conn-a", ExternalChatID: "chat-a", ExternalThreadID: "thread-a"}
	if _, err := h.svc.ResolveChannelWork(h.ctx, h.principal, query); !errors.Is(err, ErrNotFound) {
		t.Fatalf("internal participation authorized Bot input: %v", err)
	}
	saved.State = "joined"
	if _, err := h.svc.SaveParticipation(h.ctx, h.principal, saved); err != nil {
		t.Fatal(err)
	}
	routed, err := h.svc.ResolveChannelWork(h.ctx, h.principal, ChannelRouteQuery{OwnerUserID: h.principal.SubjectID, Provider: "feishu", InstallationKey: "install-a", ConnectionID: "conn-a", ExternalChatID: "chat-a", ExternalThreadID: "thread-a"})
	if err != nil || routed.ID != alice.ID {
		t.Fatalf("channel route = %+v %v", routed, err)
	}
	if _, err := h.svc.ResolveChannelWork(h.ctx, h.principal, ChannelRouteQuery{OwnerUserID: h.principal.SubjectID, Provider: "feishu", InstallationKey: "install-a", ConnectionID: "conn-b", ExternalChatID: "chat-a", ExternalThreadID: "thread-a"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other connection matched: %v", err)
	}
	if err := RejectNonHumanSender("bot"); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	receipt, replayed, err := h.svc.ClaimBusinessReceipt(h.ctx, h.principal, BusinessReceiptInput{ConnectionID: "conn-a", ExternalEventID: "event-1", OwnerUserID: h.principal.SubjectID, RootID: alice.ID, CommandDigest: "cmd-1"})
	if err != nil || replayed || receipt.RootID != alice.ID {
		t.Fatalf("receipt = %+v replayed=%v %v", receipt, replayed, err)
	}
	if _, replayed, err = h.svc.ClaimBusinessReceipt(h.ctx, h.principal, BusinessReceiptInput{ConnectionID: "conn-a", ExternalEventID: "event-1", OwnerUserID: h.principal.SubjectID, RootID: alice.ID, CommandDigest: "cmd-1"}); err != nil || !replayed {
		t.Fatalf("duplicate callback accepted again: replayed=%v %v", replayed, err)
	}
	if _, _, err = h.svc.ClaimBusinessReceipt(h.ctx, h.principal, BusinessReceiptInput{ConnectionID: "conn-a", ExternalEventID: "event-1", OwnerUserID: h.principal.SubjectID, RootID: alice.ID, CommandDigest: "cmd-other"}); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("changed callback reused the receipt: %v", err)
	}

}

// TestHistoricalShareContextRemainsReadable 核对旧快照只读查询与普通 Root 加载互不干扰。
func TestHistoricalShareContextRemainsReadable(t *testing.T) {
	h := newHarness(t)
	group := h.openFusion("conv-old-group", "turn-old-group")
	ordinary := h.openFusion("conv-normal", "turn-normal")
	_, err := h.pool.Exec(h.ctx, `INSERT INTO collaboration_share_snapshots
		(id,command_id,owner_user_id,content_digest,content_version,content_text,target_audience_id,group_root_id,created_at,content_ref,target_conversation_id,intent)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,now(),$9,$10,'continue')`,
		"old-share", "old-command", h.principal.SubjectID, "old-digest", "message@v1", "旧群正文", group.Audience.ID, group.ID, "old-message", "conv-old-group")
	if err != nil {
		t.Fatal(err)
	}
	conversation, message, version, digest, err := h.repo.GroupShareRef(h.ctx, group.ID)
	if err != nil || conversation != "conv-old-group" || message != "old-message" || version != "message@v1" || digest != "old-digest" {
		t.Fatalf("old share ref = %q %q %q %q %v", conversation, message, version, digest, err)
	}
	text, storedDigest, err := h.repo.GroupContext(h.ctx, group.ID)
	if err != nil || text != "旧群正文" || storedDigest != "old-digest" {
		t.Fatalf("old group context = %q %q %v", text, storedDigest, err)
	}
	historical := group
	historical.Source = SourceShareContinuation
	historical.SourceTurnID = "old-share"
	if authorized, err := h.repo.HistoricalShareAuthorized(h.ctx, historical); err != nil || !authorized {
		t.Fatalf("matching historical share denied: authorized=%v err=%v", authorized, err)
	}
	for name, mutate := range map[string]func(*Root){
		"share id":     func(root *Root) { root.SourceTurnID = "other-share" },
		"group root":   func(root *Root) { root.ID = ordinary.ID },
		"owner":        func(root *Root) { root.OwnerUserID = "other-owner" },
		"audience":     func(root *Root) { root.Audience.ID = "other-audience" },
		"conversation": func(root *Root) { root.ConversationID = "other-conversation" },
	} {
		changed := historical
		mutate(&changed)
		if authorized, err := h.repo.HistoricalShareAuthorized(h.ctx, changed); err != nil || authorized {
			t.Fatalf("%s scope accepted: authorized=%v err=%v", name, authorized, err)
		}
	}
	if _, err := h.pool.Exec(h.ctx, `UPDATE collaboration_share_snapshots SET intent='publish' WHERE id='old-share'`); err != nil {
		t.Fatal(err)
	}
	if authorized, err := h.repo.HistoricalShareAuthorized(h.ctx, historical); err != nil || authorized {
		t.Fatalf("non-continuation share accepted: authorized=%v err=%v", authorized, err)
	}
	if _, err := h.pool.Exec(h.ctx, `UPDATE collaboration_share_snapshots SET intent='continue', target_conversation_id='' WHERE id='old-share'`); err != nil {
		t.Fatal(err)
	}
	if authorized, err := h.repo.HistoricalShareAuthorized(h.ctx, historical); err != nil || authorized {
		t.Fatalf("legacy empty target widened authority: authorized=%v err=%v", authorized, err)
	}
	if got, err := h.repo.GetRoot(h.ctx, ordinary.ID); err != nil || got.ID != ordinary.ID {
		t.Fatalf("ordinary root changed: %+v %v", got, err)
	}
	conversation, message, version, digest, err = h.repo.GroupShareRef(h.ctx, ordinary.ID)
	if err != nil || conversation != "" || message != "" || version != "" || digest != "" {
		t.Fatalf("ordinary root acquired share ref: %q %q %q %q %v", conversation, message, version, digest, err)
	}
}
