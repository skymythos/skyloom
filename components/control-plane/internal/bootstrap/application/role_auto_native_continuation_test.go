package application

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 角色执行终态是替身；结果账本、续接入口和 Main 新回合是实际 CP -> Runner RPC/SQLite。
func exerciseNativeMemberContinuation(t *testing.T, a *roleAutoRuntime, app *workspaceagent.Application, runner *workspaceagent.LocalConversationRepository, transport collaboration.LocalTransport, p identity.Principal, root collaborationrun.Root, wait func(string, workspaceagent.TurnStatus) workspaceagent.ConversationDetail) {
	t.Helper()
	ctx := identity.WithPrincipal(t.Context(), p)
	local := &collaboration.LocalRepository{Transport: transport}
	lock := collaboration.AgentLock{AssetID: "fixture-developer", ReleaseID: "fixture-release", ReleaseVersion: "1", ReleaseDigest: "fixture-release-digest", ExecutionKind: assetlibrary.AgentExecutionManagedRole, ManagedRole: &assetlibrary.ManagedRoleSpec{CapabilityRefs: []assetlibrary.ManagedCapabilityReference{publishedCapability("skill", "go", "a")}}}
	target := collaboration.ExecutionTarget{Kind: collaboration.ExecutionTargetCloud, OwnerID: p.SubjectID, EnvironmentID: "env-fixture", Generation: 7}
	member := collaboration.Session{ID: "native-fixture-member", RecommendationID: "native-fixture-recommend", UserID: p.SubjectID, WorkspaceID: root.WorkspaceID, ConversationID: root.ConversationID, Agent: lock, Status: collaboration.SessionReady, Revision: 1, ExecutionBinding: &collaboration.ExecutionBinding{RuntimeID: "codex", GatewayID: "gateway-fixture", Model: "fixture"}}
	rec := collaboration.Recommendation{ID: member.RecommendationID, ConversationID: root.ConversationID, WorkspaceID: root.WorkspaceID, UserID: p.SubjectID, Agent: lock, Status: collaboration.RecommendationPending, Revision: 1, IdempotencyKey: "native-fixture-recommend"}
	event := func(id string) collaboration.Event {
		return collaboration.Event{ID: id, ConversationID: root.ConversationID, SessionID: member.ID, ActorUserID: p.SubjectID, Type: collaboration.EventInvocationProgress}
	}
	if _, err := local.CreateRecommendation(ctx, rec, event("recommended")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := local.DecideRecommendation(ctx, rec.ID, p.SubjectID, 1, collaboration.RecommendationConfirmed, member, event("confirmed")); err != nil {
		t.Fatal(err)
	}
	a.authority.roles = &autoMemberAuthority{session: member, target: target}
	participant, err := a.authority.CurrentTarget(ctx, p, collaborationrun.TargetScope{OwnerUserID: p.SubjectID, OrganizationID: root.OrganizationID, WorkspaceID: root.WorkspaceID, ConversationID: root.ConversationID, Audience: root.Audience}, member.ID)
	if err != nil {
		t.Fatal(err)
	}
	participant.ProfileDigest = "release-default:" + lock.ReleaseDigest
	service, err := collaborationrun.New(collaborationrun.Config{BudgetMode: collaborationrun.BudgetNone, Repository: a.repo, Authority: a.authority, Targets: autoRuntimeTarget{participant}, Checker: a.authority, ManagedRoles: ensureManaged{}, ProofMaxAge: time.Minute, LeaseTTL: time.Minute, Owner: "native-continuation-fixture"})
	if err != nil {
		t.Fatal(err)
	}
	a.service = service
	enrolled, err := service.BeginEnrollment(ctx, p, collaborationrun.EnrollmentInput{RootID: root.ID, CommandID: "member", AgentID: lock.AssetID, ReleaseID: lock.ReleaseID, ReleaseDigest: lock.ReleaseDigest, ProfileDigest: participant.ProfileDigest})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.PrepareEnrollment(ctx, p, collaborationrun.PrepareEnrollmentInput{RootID: root.ID, CommandID: enrolled.CommandID, SessionID: member.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.JoinEnrollment(ctx, p, collaborationrun.JoinEnrollmentInput{RootID: root.ID, CommandID: enrolled.CommandID, ExpectedSetRevision: root.ParticipantSetRevision, Participant: participant}); err != nil {
		t.Fatal(err)
	}
	d, err := service.Admit(ctx, p, collaborationrun.AdmitRequest{RootID: root.ID, DelegationID: "native-fixture-delegation", CoordinatorID: root.CoordinatorID, TargetSessionID: member.ID, InputSHA256: roleAutoDigest("fixture work")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.BeginDispatch(ctx, d.Delegation.ID, d.Delegation.Fence); err != nil {
		t.Fatal(err)
	}
	member.Status = collaboration.SessionWorking
	member.Revision = 2
	member.LastInvocationID = d.Delegation.ID
	member.LastInvocationTurnID = root.SourceTurnID
	member.ExecutionID = "fixture-member-execution"
	member.ExecutionTarget = &target
	if _, err = local.UpdateSession(ctx, member, 1, event("member-running")); err != nil {
		t.Fatal(err)
	}
	member.Status = collaboration.SessionReady
	member.Revision = 3
	member.LastOutput = "固定版本产物已准备，测试未执行。"
	if _, err = local.UpdateSession(ctx, member, 2, event("member-completed")); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Complete(ctx, d.Delegation.ID, d.Delegation.Fence, collaborationrun.TerminalEvidence{State: collaborationrun.DelegationSucceeded, CompletionID: "fixture-complete", ExecutionID: member.ExecutionID}); err != nil {
		t.Fatal(err)
	}
	// 直接沟通只有显式影响工作时才进入 Root，普通交流不转发给 Main。
	q := collaboration.DirectDispatchRequest{WorkspaceID: root.WorkspaceID, ConversationID: root.ConversationID, AgentAssetID: lock.AssetID, ReleaseVersion: lock.ReleaseVersion, SessionID: member.ID, Instruction: "把验收条件改为固定版本 2", IdempotencyKey: "direct-change", WorkIntent: "discussion"}
	if scope, err := a.PrepareWorkDirect(ctx, p, q, member); err != nil || scope != "" {
		t.Fatalf("ordinary side chat entered Work: %q %v", scope, err)
	}
	q.WorkIntent = "change"
	q.ExpectedRequirementRevision = 1
	workID, err := a.PrepareWorkDirect(ctx, p, q, member)
	if err != nil || workID != root.ID {
		t.Fatalf("direct route=%q %v", workID, err)
	}
	direct, err := local.DirectDispatch(ctx, p.SubjectID, root.WorkspaceID, root.ConversationID, q.IdempotencyKey, api.DirectDispatch{WorkRootID: root.ID, SessionID: member.ID, AgentAssetID: lock.AssetID, ReleaseVersion: lock.ReleaseVersion, DisplayName: "fixture-developer", Instruction: q.Instruction, MessageID: "direct-change-message", TurnID: "direct-change-turn", RequestSHA256: roleAutoDigest(q.Instruction)})
	if err != nil || !direct.Fresh || direct.Acceptance.Turn.WorkRootID != root.ID {
		t.Fatalf("same SQLite direct admission=%+v %v", direct, err)
	}
	preparedRoles := &ensurePreparer{lock: lock, session: member}
	a.control = roleAutoExecution{repo: a.repo, roles: preparedRoles, principals: a.authority.principals, executions: &autoRuntimeExecutions{states: map[string]managedruntime.State{}}}
	invoked, err := a.DispatchWorkDirect(ctx, p, root.ID, q, member, direct.Acceptance.Turn.ID, "native-direct-change")
	if err != nil || invoked.Status != collaboration.SessionWorking {
		t.Fatalf("direct dispatch=%+v %v", invoked, err)
	}
	changed, err := a.repo.GetDelegation(ctx, invoked.InvocationID)
	if err != nil || changed.SourceTurnID != direct.Acceptance.Turn.ID || changed.RequirementRevision != 2 {
		t.Fatalf("direct source/version lost: %+v %v", changed, err)
	}
	member.Status = collaboration.SessionWorking
	member.Revision = 4
	member.LastInvocationID = changed.ID
	member.LastInvocationTurnID = changed.SourceTurnID
	member.ExecutionID = invoked.ExecutionID
	if _, err = local.UpdateSession(ctx, member, 3, event("change-running")); err != nil {
		t.Fatal(err)
	}
	member.Status = collaboration.SessionReady
	member.Revision = 5
	member.LastOutput = "已按需求版本 2 准备；未运行测试。"
	if _, err = local.UpdateSession(ctx, member, 4, event("change-done")); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Complete(ctx, changed.ID, changed.Fence, collaborationrun.TerminalEvidence{State: collaborationrun.DelegationSucceeded, CompletionID: "fixture-change-complete", ExecutionID: member.ExecutionID}); err != nil {
		t.Fatal(err)
	}
	current, err := a.repo.GetRoot(ctx, root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.advanceNativeMain(ctx, current); err != nil {
		t.Fatal(err)
	}
	current, err = a.repo.GetRoot(ctx, root.ID)
	if err != nil || current.State != collaborationrun.RootActive {
		t.Fatalf("Main finished before consuming results: %+v %v", current, err)
	}
	app.HandleCollaborationBatch = a.HandleBatch
	if err = app.ReconcileCollaboration(ctx, p); err != nil {
		t.Fatal(err)
	}
	parent, err := a.repo.Coordinator(ctx, root.ID)
	if err != nil || parent.NativeTurnID == root.SourceTurnID || parent.ContinuationID == "" {
		t.Fatalf("native continuation missing: %+v %v", parent, err)
	}
	detail := wait(parent.NativeTurnID, workspaceagent.TurnSucceeded)
	if detail.Conversation.ID != root.ConversationID {
		t.Fatal("continuation created another conversation")
	}
	batches, err := runner.PendingCollaboration(ctx, p.SubjectID)
	if err != nil || len(batches) != 0 {
		t.Fatalf("same Runner result was not consumed: %v %v", batches, err)
	}
	if err = app.ReconcileCollaboration(ctx, p); err != nil {
		t.Fatal(err)
	}
	again, err := a.repo.Coordinator(ctx, root.ID)
	if err != nil || again.ID != parent.ID {
		t.Fatalf("replay created another Main: %+v %v", again, err)
	}
	if _, err = service.RecordDelivery(ctx, p, collaborationrun.DeliveryInput{RootID: root.ID, ExpectedRequirementRevision: 2, ArtifactDigest: "fixture-exact-artifact", Tested: false, EvidenceNote: "fixture tests not claimed"}); err != nil {
		t.Fatal(err)
	}
	tools, err := (webLedBridge{auto: a}).ResolveWorkTools(ctx, p, root.WorkspaceID, root.ConversationID, parent.NativeTurnID)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		if tool.Definition().Name != "skymythos_work_review" {
			continue
		}
		_, err = tool.Execute(ctx, agentruntime.RuntimeToolCall{Name: "skymythos_work_review__v1", WorkspaceID: root.WorkspaceID, TurnID: parent.NativeTurnID, Arguments: json.RawMessage(`{"delegationId":"native-fixture-delegation","requirementRevision":2,"artifactDigest":"fixture-exact-artifact","conclusion":"looks good","tested":true,"evidenceRef":"model-invented"}`)})
		if err == nil {
			t.Fatal("model invented test proof")
		}
	}
}
