package application

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5/pgxpool"
)

type sl01MockChat struct {
	parent       workspaceagent.ConversationDetail
	child        workspaceagent.ConversationDetail
	project      api.Project
	thread       api.Thread
	accepted     map[string]workspaceagent.Acceptance
	starts       int
	receipts     *sl01MockAck
	cancelCalled int
}

func (c *sl01MockChat) GetConversation(_ context.Context, p identity.Principal, ws, id string) (workspaceagent.ConversationDetail, error) {
	if p.SubjectID != c.project.UserID || ws != c.project.WorkspaceID {
		return workspaceagent.ConversationDetail{}, workspaceagent.ErrForbidden
	}
	switch id {
	case c.parent.Conversation.ID:
		return c.parent, nil
	case c.child.Conversation.ID:
		return c.child, nil
	default:
		return workspaceagent.ConversationDetail{}, workspaceagent.ErrNotFound
	}
}

func (c *sl01MockChat) GetConversationEvidence(ctx context.Context, p identity.Principal, ws, id string) (workspaceagent.ConversationDetail, error) {
	return c.GetConversation(ctx, p, ws, id)
}

func (c *sl01MockChat) ListConversations(context.Context, identity.Principal, string, workspaceagent.ConversationType) ([]workspaceagent.Conversation, error) {
	return nil, nil
}

func (c *sl01MockChat) ProjectOperation(_ context.Context, _ identity.Principal, q api.Request) (json.RawMessage, error) {
	switch q.Operation {
	case "project.get":
		return json.Marshal(c.project)
	case "project.thread.get":
		return json.Marshal(c.thread)
	case "project.thread.list":
		return json.Marshal([]api.Thread{c.thread})
	default:
		return nil, workspaceagent.ErrNotFound
	}
}

func (c *sl01MockChat) FindTurnAcceptance(_ context.Context, _ identity.Principal, _, key string) (workspaceagent.Acceptance, error) {
	if acc, ok := c.accepted[key]; ok {
		return acc, nil
	}
	return workspaceagent.Acceptance{}, workspaceagent.ErrNotFound
}

func (c *sl01MockChat) SubmitCollaborationBatch(_ context.Context, p identity.Principal, b api.CollaborationBatch, key string) (workspaceagent.Acceptance, error) {
	if acc, ok := c.accepted[key]; ok {
		return acc, nil
	}
	c.starts++
	turnID := workspaceagent.StableTurnID(p.SubjectID, b.WorkspaceID, key, workspaceagent.ConversationTypeAgentSession)
	turn := workspaceagent.Turn{
		ID: turnID, ConversationID: b.ConversationID, WorkspaceID: b.WorkspaceID, UserID: p.SubjectID,
		Status: workspaceagent.TurnQueued, ThreadSourceTurnID: "turn",
		WorkItemID: c.thread.WorkItemID, ExecutionGeneration: c.thread.ExecutionGeneration, RequirementsRevision: c.thread.RequirementsRevision,
	}
	acc := workspaceagent.Acceptance{Conversation: c.child.Conversation, Turn: turn}
	c.accepted[key] = acc
	c.child.Turns = append(c.child.Turns, turn)
	c.receipts.batches = nil
	c.receipts.pending = false
	return acc, nil
}

func (c *sl01MockChat) CancelTurn(context.Context, identity.Principal, workspaceagent.CancelTurnRequest) (workspaceagent.Turn, workspaceagent.Event, error) {
	c.cancelCalled++
	return workspaceagent.Turn{}, workspaceagent.Event{}, nil
}

type sl01MockAck struct {
	pending bool
	batches []api.CollaborationBatch
	wait    *api.ThreadMemberWait
	waitErr error
	execs   map[string]api.TurnExecution
	stopped map[string]api.TurnStopped
	acked   []api.CollaborationAcknowledgement
}

func (a *sl01MockAck) FinalizeCollaboration(context.Context, string, string, string, api.CollaborationFinalization) error {
	return nil
}

func (a *sl01MockAck) AcknowledgeCollaboration(_ context.Context, _, _, _ string, ack api.CollaborationAcknowledgement) error {
	a.acked = append(a.acked, ack)
	a.batches = nil
	a.pending = false
	return nil
}

func (a *sl01MockAck) PendingCollaboration(context.Context, string) ([]api.CollaborationBatch, error) {
	return a.batches, nil
}

func (a *sl01MockAck) HasPendingCollaboration(context.Context, string, string, string) (bool, error) {
	return a.pending, nil
}

func (a *sl01MockAck) GetThreadTurnExecution(_ context.Context, _, _, conv, turn string) (api.TurnExecution, error) {
	if exec, ok := a.execs[conv+":"+turn]; ok {
		return exec, nil
	}
	return api.TurnExecution{}, workspaceagent.ErrNotFound
}

func (a *sl01MockAck) WaitThreadTurnStopped(_ context.Context, _, _, conv, turn string) (api.TurnStopped, error) {
	if proof, ok := a.stopped[conv+":"+turn]; ok {
		return proof, nil
	}
	return api.TurnStopped{}, workspaceagent.ErrConflict
}

func (a *sl01MockAck) GetThreadMemberWait(_ context.Context, _, _, _, _ string) (api.ThreadMemberWait, error) {
	if a.waitErr != nil {
		return api.ThreadMemberWait{}, a.waitErr
	}
	if a.wait == nil {
		return api.ThreadMemberWait{}, workspaceagent.ErrNotFound
	}
	return *a.wait, nil
}

type sl01Fixture struct {
	pool       *pgxpool.Pool
	repo       *collaborationrun.PostgresRepository
	auto       *roleAutoRuntime
	chat       *sl01MockChat
	ack        *sl01MockAck
	principals *autoPrincipals
	principal  identity.Principal
	parentRoot collaborationrun.Root
	memberRoot collaborationrun.Root
	exec       collaborationrun.ThreadExecution
	target     collaborationrun.ExecutionTarget
}

func newSL01Fixture(t *testing.T) *sl01Fixture {
	t.Helper()
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo, err := collaborationrun.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	authority, principals, _, source, proof := autoAuthorityFixture()
	project := api.Project{ID: "proj-1", UserID: "owner", WorkspaceID: "ws", MainConversationID: "conv", Name: "SL01"}
	thread := api.Thread{ID: "child-conv", WorkspaceID: "ws", ProjectID: project.ID, ParentConversationID: "conv", State: api.ThreadActive, WorkItemID: "work-1", ExecutionGeneration: 1, RequirementsRevision: 2}
	source.detail.Conversation.ProjectID = project.ID
	source.detail.Conversation.AgentBotID = workspaceagent.FusionBotAgentID
	childConv := workspaceagent.Conversation{ID: "child-conv", ThreadID: "child-conv", UserID: "owner", WorkspaceID: "ws", ProjectID: project.ID, ParentConversationID: "conv", Type: workspaceagent.ConversationTypeAgentSession, AgentBotID: workspaceagent.FusionBotAgentID}
	ack := &sl01MockAck{execs: map[string]api.TurnExecution{}, stopped: map[string]api.TurnStopped{}}
	chat := &sl01MockChat{
		project: project, thread: thread,
		parent:   source.detail,
		child:    workspaceagent.ConversationDetail{Conversation: childConv, Turns: []workspaceagent.Turn{{ID: "child-t1", ConversationID: "child-conv", WorkspaceID: "ws", UserID: "owner", ThreadSourceTurnID: "turn", WorkItemID: "work-1", ExecutionGeneration: 1, RequirementsRevision: 2, Status: workspaceagent.TurnYielded}}},
		accepted: map[string]workspaceagent.Acceptance{},
		receipts: ack,
	}
	authority.chat, authority.now = chat, repo.Now
	service, err := collaborationrun.New(collaborationrun.Config{BudgetMode: collaborationrun.BudgetNone, Repository: repo, Authority: authority, Targets: autoRuntimeTarget{}, Checker: authority, ProofMaxAge: time.Minute, LeaseTTL: time.Minute, Owner: "sl01"})
	if err != nil {
		t.Fatal(err)
	}
	p := principals.principal
	parentRoot, err := service.OpenRoot(ctx, p, collaborationrun.OpenRootRequest{Proof: proof, ContractVersion: collaborationrun.ContractFusionBot, CoordinatorSessionID: "conv"})
	if err != nil {
		t.Fatal(err)
	}
	target := collaborationrun.ExecutionTarget{Kind: collaborationrun.TargetDevelopmentEnvironment, ID: "thread-fixture-env", Generation: 7}
	if err = repo.BindNativeCoordinator(ctx, collaborationrun.CoordinatorActivation{ID: "parent-act-1", RootID: parentRoot.ID, SessionID: "conv", InvocationID: "parent-act-1", Target: target, NativeTurnID: "turn"}); err != nil {
		t.Fatal(err)
	}
	auto := &roleAutoRuntime{repo: repo, service: service, authority: authority, ack: ack, conversations: chat, mainTargets: threadMainTarget{owner: p.SubjectID}}
	exec, err := repo.RegisterThreadExecution(ctx, collaborationrun.ThreadExecution{
		ID: "exec-child-t1", RootID: parentRoot.ID, OwnerUserID: "owner", WorkspaceID: "ws",
		ParentConversationID: "conv", SourceTurnID: "turn",
		ConversationID: "child-conv", TurnID: "child-t1", StartKey: "dispatch-submit-op-1",
		RequestDigest: roleAutoDigest("child-t1"),
		WorkItemID:    "work-1", ExecutionGeneration: 1, RequirementsRevision: 2,
		Target: target,
	})
	if err != nil {
		t.Fatal(err)
	}
	exec, err = repo.MarkThreadExecution(ctx, exec.ID, exec.Revision, collaborationrun.ThreadAccepted)
	if err != nil {
		t.Fatal(err)
	}
	memberRoot := openMemberRootForSL01(t, ctx, pool, repo, target)
	seedSL01Delegation(t, ctx, pool, memberRoot.ID, "inv-1", "mem-1")
	ack.execs["child-conv:child-t1"] = api.TurnExecution{
		UserID: "owner", WorkspaceID: "ws", ConversationID: "child-conv", ThreadID: "child-conv",
		ParentConversationID: "conv", ThreadSourceTurnID: "turn", TurnID: "child-t1",
		WorkItemID: "work-1", ExecutionGeneration: 1, RequirementsRevision: 2,
		Status: "yielded", Revision: 3, RuntimeGeneration: 7, Usage: []api.TurnUsage{},
	}
	ack.stopped["child-conv:child-t1"] = api.TurnStopped{Stopped: true, WorkspaceID: "ws", ConversationID: "child-conv", TurnID: "child-t1", RuntimeGeneration: 7, Status: "yielded"}
	return &sl01Fixture{pool: pool, repo: repo, auto: auto, chat: chat, ack: ack, principals: principals, principal: p, parentRoot: parentRoot, memberRoot: memberRoot, exec: exec, target: target}
}

func openMemberRootForSL01(t *testing.T, ctx context.Context, pool *pgxpool.Pool, repo *collaborationrun.PostgresRepository, target collaborationrun.ExecutionTarget) collaborationrun.Root {
	t.Helper()
	now := time.Now().UTC()
	id := "member-root-sl01"
	_, err := pool.Exec(ctx, `INSERT INTO collaboration_roots(id,organization_id,workspace_id,conversation_id,owner_user_id,root_request_key,proof_digest,source_kind,source_turn_id,source_message_id,coordinator_id,project_authority,project_id,audience_kind,audience_id,policy_version,budget_mode,max_concurrency,max_total_delegations,max_depth,max_rework_per_task,max_continuations,max_total_tokens,max_total_cost_micros,currency,root_ttl_seconds,reserve_tokens,reserve_cost_micros,window_max_roots,window_max_delegations,window_max_tokens,window_max_cost_micros,deadline_at,authority_checked_at,state,contract_version,coordinator_session_id,created_at,updated_at)
		VALUES($1,'org','ws','child-conv','owner','mem-req-1',$2,'web_turn','child-t1','child-m1','fusion-bot','execution_project','proj-1','direct','owner',1,'none',4,0,1,2,0,0,0,'',0,0,0,0,0,0,0,$3,$3,'active',2,'child-conv',$3,$3)`,
		id, roleAutoDigest(id), now)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.BindNativeCoordinator(ctx, collaborationrun.CoordinatorActivation{ID: "mem-act-1", RootID: id, SessionID: "child-conv", InvocationID: "mem-act-1", Target: target, NativeTurnID: "child-t1"}); err != nil {
		t.Fatal(err)
	}
	root, err := repo.GetRoot(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func seedSL01Delegation(t *testing.T, ctx context.Context, pool *pgxpool.Pool, rootID, delegationID, sessionID string) {
	t.Helper()
	now := time.Now().UTC()
	_, err := pool.Exec(ctx, `INSERT INTO collaboration_participants(root_id,session_id,agent_id,release_id,release_version,release_digest,owner_user_id,organization_id,workspace_id,project_authority,project_id,exec_kind,exec_id,exec_generation,audience_digest)
		VALUES($1,$2,'agent-1','rel-1','1.0.0',$3,'owner','org','ws','execution_project','proj-1','development_environment','thread-fixture-env',7,$3)`,
		rootID, sessionID, roleAutoDigest(sessionID))
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO collaboration_delegations(id,root_id,task_id,kind,depth,coordinator_id,target_session_id,target_agent_id,request_digest,input_sha256,state,slot_held,fence,lease_owner,lease_until,exec_kind,exec_id,exec_generation,reserved_tokens,reserved_cost_micros,completion_id,created_at,updated_at,terminal_at,enforcement,requirement_revision,binding_revision,source_turn_id)
		VALUES($1,$2,$1,'delegate',1,'fusion-bot',$3,'agent-1',$4,$4,'succeeded',false,1,'',$5,'development_environment','thread-fixture-env',7,0,0,'comp-1',$5,$5,$5,'{}',1,1,'child-t1')`,
		delegationID, rootID, sessionID, roleAutoDigest(delegationID), now)
	if err != nil {
		t.Fatal(err)
	}
}

func TestSL01YieldedWaitHoldsParentAndResumesWithSlotReacquisition(t *testing.T) {
	ctx := t.Context()
	f := newSL01Fixture(t)
	f.ack.wait = nil
	if err := f.auto.reconcileThreadExecutions(ctx); err == nil {
		t.Fatal("expected error when runner wait record missing")
	}
	missing, err := f.repo.ThreadExecution(ctx, f.exec.ID)
	if err != nil || missing.State == collaborationrun.ThreadTerminal || missing.LastStage != "verify_wait" || missing.LastError != "wait_record_missing" {
		t.Fatalf("expected verify_wait/wait_record_missing with slot held, got %+v err=%v", missing, err)
	}
	f.ack.wait = &api.ThreadMemberWait{
		WaitID: "wait-child-t1", TurnID: "child-t1", ConversationID: "child-conv", WorkspaceID: "ws",
		ThreadSourceTurnID: "turn", WorkItemID: "work-1", ExecutionGeneration: 1, RequirementsRevision: 2,
		InvocationIDs: []string{"inv-1"}, State: "waiting",
	}
	if err = f.auto.advanceNativeMain(ctx, f.memberRoot); err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(ctx, `UPDATE collaboration_thread_executions SET next_observe_at=NULL WHERE id=$1`, f.exec.ID); err != nil {
		t.Fatal(err)
	}
	if err = f.auto.reconcileThreadExecutions(ctx); err != nil {
		t.Fatal(err)
	}
	settled, err := f.repo.ThreadExecution(ctx, f.exec.ID)
	if err != nil || settled.State != collaborationrun.ThreadTerminal || settled.TerminalStatus != "yielded" {
		t.Fatalf("settled T1 = %+v err=%v, want terminal/yielded", settled, err)
	}
	parentAfter, err := f.repo.GetRoot(ctx, f.parentRoot.ID)
	if err != nil || parentAfter.State != collaborationrun.RootActive || parentAfter.ActiveCount != 0 {
		t.Fatalf("parentRoot = %+v err=%v, want active with 0 slots", parentAfter, err)
	}
	pending, err := f.auto.pendingNativeThreadWork(ctx, f.principal, parentAfter, f.chat.parent.Conversation)
	if err != nil || !pending {
		t.Fatalf("pendingNativeThreadWork = (%v, %v), want true while wait open", pending, err)
	}
	batch := api.CollaborationBatch{
		ID: "batch-1", WorkspaceID: "ws", ConversationID: "child-conv",
		Receipts: []api.CollaborationReceipt{{ID: "rec-1", WorkspaceID: "ws", ConversationID: "child-conv", SessionID: "mem-1", InvocationID: "inv-1", SourceTurnID: "child-t1", Status: "ready", Text: "ok"}},
	}
	f.ack.batches = []api.CollaborationBatch{batch}
	f.ack.pending = true
	handled, err := f.auto.HandleBatch(ctx, f.principal, batch)
	if err != nil || !handled || f.chat.starts != 1 {
		t.Fatalf("HandleBatch = (%v, %v) starts=%d", handled, err, f.chat.starts)
	}
	waitAfter, err := f.repo.WaitByContinuation(ctx, batch.ID)
	if err != nil || waitAfter.State != collaborationrun.MemberWaitResumed || waitAfter.ResumeExecutionID == "" {
		t.Fatalf("waitAfter = %+v err=%v, want resumed with ResumeExecutionID", waitAfter, err)
	}
	parentResumed, err := f.repo.GetRoot(ctx, f.parentRoot.ID)
	if err != nil || parentResumed.ActiveCount != 1 {
		t.Fatalf("expected resumed turn to reacquire slot, active_count=%d err=%v", parentResumed.ActiveCount, err)
	}
}

func TestSL01SupersededWorkVersionArchivesBatchWithoutResuming(t *testing.T) {
	ctx := t.Context()
	f := newSL01Fixture(t)
	f.ack.wait = &api.ThreadMemberWait{
		WaitID: "wait-child-t1", TurnID: "child-t1", ConversationID: "child-conv", WorkspaceID: "ws",
		ThreadSourceTurnID: "turn", WorkItemID: "work-1", ExecutionGeneration: 1, RequirementsRevision: 2,
		InvocationIDs: []string{"inv-1"}, State: "waiting",
	}
	if err := f.auto.advanceNativeMain(ctx, f.memberRoot); err != nil {
		t.Fatal(err)
	}
	if err := f.auto.reconcileThreadExecutions(ctx); err != nil {
		t.Fatal(err)
	}
	f.chat.thread.RequirementsRevision = 3
	batch := api.CollaborationBatch{
		ID: "batch-old", WorkspaceID: "ws", ConversationID: "child-conv",
		Receipts: []api.CollaborationReceipt{{ID: "rec-old", WorkspaceID: "ws", ConversationID: "child-conv", SessionID: "mem-1", InvocationID: "inv-1", SourceTurnID: "child-t1", Status: "ready", Text: "stale"}},
	}
	f.ack.batches = []api.CollaborationBatch{batch}
	f.ack.pending = true
	handled, err := f.auto.HandleBatch(ctx, f.principal, batch)
	if err != nil || !handled || f.chat.starts != 0 || len(f.ack.acked) != 1 {
		t.Fatalf("expected superseded batch archived without resume: handled=%v err=%v starts=%d acked=%d", handled, err, f.chat.starts, len(f.ack.acked))
	}
}

func TestSL01ParentStopCascadesToMemberRootAndBlocksResume(t *testing.T) {
	ctx := t.Context()
	f := newSL01Fixture(t)
	f.ack.wait = &api.ThreadMemberWait{
		WaitID: "wait-child-t1", TurnID: "child-t1", ConversationID: "child-conv", WorkspaceID: "ws",
		ThreadSourceTurnID: "turn", WorkItemID: "work-1", ExecutionGeneration: 1, RequirementsRevision: 2,
		InvocationIDs: []string{"inv-1"}, State: "waiting",
	}
	if err := f.auto.advanceNativeMain(ctx, f.memberRoot); err != nil {
		t.Fatal(err)
	}
	if err := f.auto.reconcileThreadExecutions(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.repo.RequestStop(ctx, f.parentRoot.ID, collaborationrun.StopCancel, "user_stop"); err != nil {
		t.Fatal(err)
	}
	if err := f.repo.StopChildMemberRoots(ctx, f.parentRoot.ID, "parent_root_stopped"); err != nil {
		t.Fatal(err)
	}
	memberAfter, err := f.repo.GetRoot(ctx, f.memberRoot.ID)
	if err != nil || (memberAfter.State != collaborationrun.RootCancelling && memberAfter.State != collaborationrun.RootCancelled) {
		t.Fatalf("memberRoot = %+v err=%v, want cancelling/cancelled", memberAfter, err)
	}
	batch := api.CollaborationBatch{
		ID: "batch-after-stop", WorkspaceID: "ws", ConversationID: "child-conv",
		Receipts: []api.CollaborationReceipt{{ID: "rec-stop", WorkspaceID: "ws", ConversationID: "child-conv", SessionID: "mem-1", InvocationID: "inv-1", SourceTurnID: "child-t1", Status: "ready", Text: "late"}},
	}
	f.ack.batches = []api.CollaborationBatch{batch}
	f.ack.pending = true
	_, err = f.auto.HandleBatch(ctx, f.principal, batch)
	if err == nil && f.chat.starts != 0 {
		t.Fatalf("resume started after parent stop: starts=%d err=%v", f.chat.starts, err)
	}
	if !errors.Is(err, collaborationrun.ErrRootNotActive) && f.chat.starts != 0 {
		t.Fatalf("unexpected result: err=%v starts=%d", err, f.chat.starts)
	}
}
