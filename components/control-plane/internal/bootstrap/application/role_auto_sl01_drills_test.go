package application

import (
	"context"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type drillControl struct {
	observe func(collaborationrun.ExecutionRef) (collaborationrun.ExecutionObservation, error)
}

func (c drillControl) Capabilities() collaborationrun.ExecutionCapabilities {
	return collaborationrun.ExecutionCapabilities{CanLookup: true, CanCancel: true}
}

func (c drillControl) Lookup(_ context.Context, ref collaborationrun.ExecutionRef) (collaborationrun.ExecutionObservation, error) {
	return c.observe(ref)
}

func (drillControl) Cancel(context.Context, collaborationrun.ExecutionRef) error {
	return nil
}

func newDrillReconciler(t *testing.T, f *sl01Fixture, control collaborationrun.ExecutionControl) *collaborationrun.Reconciler {
	t.Helper()
	r, err := collaborationrun.NewReconciler(collaborationrun.ReconcilerConfig{
		Repository: f.repo, Control: control, Submitter: f.auto, Checker: f.auto.authority,
		Owner: "drill-recon", LeaseTTL: 2 * time.Minute, PollInterval: time.Second, MaxPollInterval: 5 * time.Second,
		AuthorityInterval: 15 * time.Second, BatchSize: 50,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.auto.reconciler = r
	return r
}

func yieldSL01Turn(t *testing.T, f *sl01Fixture, waitID string, invocations []string) {
	t.Helper()
	f.ack.wait = &api.ThreadMemberWait{
		WaitID: waitID, TurnID: "child-t1", ConversationID: "child-conv", WorkspaceID: "ws",
		ThreadSourceTurnID: "turn", WorkItemID: "work-1", ExecutionGeneration: 1, RequirementsRevision: 2,
		InvocationIDs: invocations, State: "waiting",
	}
	if err := f.auto.advanceNativeMain(t.Context(), f.memberRoot); err != nil {
		t.Fatal(err)
	}
	if err := f.auto.reconcileThreadExecutions(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func seedActiveDrillDelegation(t *testing.T, f *sl01Fixture, delegationID, sessionID string) {
	t.Helper()
	now := time.Now().UTC()
	_, err := f.pool.Exec(t.Context(), `INSERT INTO collaboration_participants(root_id,session_id,agent_id,release_id,release_version,release_digest,owner_user_id,organization_id,workspace_id,project_authority,project_id,exec_kind,exec_id,exec_generation,audience_digest)
		VALUES($1,$2,$3,'rel-1','1.0.0',$4,'owner','org','ws','execution_project','proj-1','development_environment','thread-fixture-env',7,$4)
		ON CONFLICT (root_id, session_id) DO NOTHING`,
		f.memberRoot.ID, sessionID, "agent-"+delegationID, roleAutoDigest(sessionID))
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.pool.Exec(t.Context(), `INSERT INTO collaboration_delegations(id,root_id,task_id,kind,depth,coordinator_id,target_session_id,target_agent_id,request_digest,input_sha256,state,slot_held,fence,lease_owner,lease_until,next_observe_at,exec_kind,exec_id,exec_generation,reserved_tokens,reserved_cost_micros,execution_id,created_at,updated_at,enforcement,requirement_revision,binding_revision,source_turn_id)
		VALUES($1,$2,$1,'delegate',1,'fusion-bot',$3,$4,$5,$5,'accepted',true,1,'dispatch-owner',$6,$7,'development_environment','thread-fixture-env',7,0,0,$8,$9,$9,'{}',1,1,'child-t1')`,
		delegationID, f.memberRoot.ID, sessionID, "agent-"+delegationID, roleAutoDigest(delegationID),
		now.Add(-time.Second), now.Add(2*time.Minute), "exec-"+delegationID, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(t.Context(), `UPDATE collaboration_roots SET active_count=active_count+1, admitted_count=admitted_count+1 WHERE id=$1`, f.memberRoot.ID); err != nil {
		t.Fatal(err)
	}
}

func TestSL01Drill1LongRunningMemberImmediateWakeWithoutTwoMinuteLeaseDelay(t *testing.T) {
	ctx := t.Context()
	f := newSL01Fixture(t)
	seedActiveDrillDelegation(t, f, "inv-long", "mem-long")
	newDrillReconciler(t, f, drillControl{observe: func(ref collaborationrun.ExecutionRef) (collaborationrun.ExecutionObservation, error) {
		return collaborationrun.ExecutionObservation{
			Phase: collaborationrun.PhaseTerminal, ExecutionID: ref.ExecutionID,
			Terminal: &collaborationrun.TerminalEvidence{
				CompletionID: "comp-long", ExecutionID: ref.ExecutionID, State: collaborationrun.DelegationSucceeded,
			},
		}, nil
	}})
	yieldSL01Turn(t, f, "wait-drill-1", []string{"inv-long"})
	if f.chat.starts != 0 {
		t.Fatalf("coordinator must not spin while waiting: starts=%d", f.chat.starts)
	}
	parentMid, err := f.repo.GetRoot(ctx, f.parentRoot.ID)
	if err != nil || parentMid.State != collaborationrun.RootActive {
		t.Fatalf("parent root stopped early: %+v err=%v", parentMid, err)
	}
	batch := api.CollaborationBatch{
		ID: "batch-drill-1", WorkspaceID: "ws", ConversationID: "child-conv",
		Receipts: []api.CollaborationReceipt{{ID: "rec-long", WorkspaceID: "ws", ConversationID: "child-conv", SessionID: "mem-long", InvocationID: "inv-long", SourceTurnID: "child-t1", Status: "ready", Text: "done"}},
	}
	f.ack.batches = []api.CollaborationBatch{batch}
	f.ack.pending = true
	handled, err := f.auto.HandleBatch(ctx, f.principal, batch)
	if err != nil || !handled || f.chat.starts != 1 {
		t.Fatalf("expected immediate wake after member completion: handled=%v err=%v starts=%d", handled, err, f.chat.starts)
	}
	d, err := f.repo.GetDelegation(ctx, "inv-long")
	if err != nil || d.State != collaborationrun.DelegationSucceeded || d.SlotHeld {
		t.Fatalf("expected inv-long settled immediately without 2m lease delay: %+v err=%v", d, err)
	}
	memberAfter, err := f.repo.GetRoot(ctx, f.memberRoot.ID)
	if err != nil || memberAfter.StopReason == "native_main_stopped" {
		t.Fatalf("unexpected native_main_stopped: %+v err=%v", memberAfter, err)
	}
}

func TestSL01Drill2ReceiptTimingsAndDuplicateDeliveryIdempotency(t *testing.T) {
	cases := []struct {
		name      string
		preArrive bool
		midYield  bool
	}{
		{name: "pre_arrival", preArrive: true},
		{name: "mid_registration", midYield: true},
		{name: "post_registration"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			f := newSL01Fixture(t)
			batch := api.CollaborationBatch{
				ID: "batch-" + tc.name, WorkspaceID: "ws", ConversationID: "child-conv",
				Receipts: []api.CollaborationReceipt{{ID: "rec-" + tc.name, WorkspaceID: "ws", ConversationID: "child-conv", SessionID: "mem-1", InvocationID: "inv-1", SourceTurnID: "child-t1", Status: "ready", Text: "ok"}},
			}
			f.ack.batches = []api.CollaborationBatch{batch}
			f.ack.pending = true
			if tc.preArrive {
				f.ack.wait = nil
				if err := f.auto.reconcileThreadExecutions(ctx); err == nil {
					t.Fatal("expected hold while wait missing")
				}
				if _, err := f.pool.Exec(ctx, `UPDATE collaboration_thread_executions SET next_observe_at=NULL WHERE id=$1`, f.exec.ID); err != nil {
					t.Fatal(err)
				}
			}
			if tc.midYield {
				f.ack.wait = &api.ThreadMemberWait{
					WaitID: "wait-" + tc.name, TurnID: "child-t1", ConversationID: "child-conv", WorkspaceID: "ws",
					ThreadSourceTurnID: "turn", WorkItemID: "work-1", ExecutionGeneration: 1, RequirementsRevision: 2,
					InvocationIDs: []string{"inv-1"}, State: "waiting",
				}
				if err := f.auto.advanceNativeMain(ctx, f.memberRoot); err != nil {
					t.Fatal(err)
				}
				if handled, err := f.auto.HandleBatch(ctx, f.principal, batch); err != nil || !handled || f.chat.starts != 1 {
					t.Fatalf("mid-yield delivery failed: handled=%v err=%v starts=%d", handled, err, f.chat.starts)
				}
				if err := f.auto.advanceThreadExecution(ctx, f.exec); err != nil {
					t.Fatal(err)
				}
			} else {
				yieldSL01Turn(t, f, "wait-"+tc.name, []string{"inv-1"})
				if handled, err := f.auto.HandleBatch(ctx, f.principal, batch); err != nil || !handled || f.chat.starts != 1 {
					t.Fatalf("delivery failed: handled=%v err=%v starts=%d", handled, err, f.chat.starts)
				}
			}
			f.ack.batches = []api.CollaborationBatch{batch}
			f.ack.pending = true
			_, _ = f.auto.HandleBatch(ctx, f.principal, batch)
			if f.chat.starts != 1 {
				t.Fatalf("duplicate delivery triggered extra turn: starts=%d", f.chat.starts)
			}
			var count int
			if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM collaboration_thread_wait_consumptions WHERE wait_id=$1`, "wait-"+tc.name).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count != 1 {
				t.Fatalf("expected single consumption record, got %d", count)
			}
		})
	}
}

func TestSL01Drill3ParallelBranchAnomalies(t *testing.T) {
	t.Run("partial_failure_wakes_and_preserves_results", func(t *testing.T) {
		ctx := t.Context()
		f := newSL01Fixture(t)
		seedActiveDrillDelegation(t, f, "inv-test", "mem-test")
		seedActiveDrillDelegation(t, f, "inv-review", "mem-review")
		now := time.Now().UTC()
		if _, err := f.pool.Exec(ctx, `UPDATE collaboration_delegations SET state='failed', slot_held=false, completion_id='comp-fail', terminal_at=$1 WHERE id='inv-test'`, now); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, `UPDATE collaboration_delegations SET state='succeeded', slot_held=false, completion_id='comp-review', terminal_at=$1 WHERE id='inv-review'`, now); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, `UPDATE collaboration_roots SET active_count=0 WHERE id=$1`, f.memberRoot.ID); err != nil {
			t.Fatal(err)
		}
		yieldSL01Turn(t, f, "wait-parallel-fail", []string{"inv-test", "inv-review"})
		batch := api.CollaborationBatch{
			ID: "batch-fail", WorkspaceID: "ws", ConversationID: "child-conv",
			Receipts: []api.CollaborationReceipt{
				{ID: "rec-test", WorkspaceID: "ws", ConversationID: "child-conv", SessionID: "mem-test", InvocationID: "inv-test", SourceTurnID: "child-t1", Status: "failed", Text: "test failed"},
				{ID: "rec-review", WorkspaceID: "ws", ConversationID: "child-conv", SessionID: "mem-review", InvocationID: "inv-review", SourceTurnID: "child-t1", Status: "ready", Text: "approved"},
			},
		}
		f.ack.batches = []api.CollaborationBatch{batch}
		f.ack.pending = true
		if handled, err := f.auto.HandleBatch(ctx, f.principal, batch); err != nil || !handled || f.chat.starts != 1 {
			t.Fatalf("parallel failure wake failed: handled=%v err=%v starts=%d", handled, err, f.chat.starts)
		}
		testDel, err := f.repo.GetDelegation(ctx, "inv-test")
		if err != nil || testDel.State != collaborationrun.DelegationFailed {
			t.Fatalf("failed result lost: %+v err=%v", testDel, err)
		}
		reviewDel, err := f.repo.GetDelegation(ctx, "inv-review")
		if err != nil || reviewDel.State != collaborationrun.DelegationSucceeded {
			t.Fatalf("review result lost: %+v err=%v", reviewDel, err)
		}
	})

	t.Run("input_required_and_paused_parent_block_resume", func(t *testing.T) {
		ctx := t.Context()
		f := newSL01Fixture(t)
		seedActiveDrillDelegation(t, f, "inv-input", "mem-input")
		if _, err := f.pool.Exec(ctx, `UPDATE collaboration_delegations SET state='waiting_input', wait_seq=1 WHERE id='inv-input'`); err != nil {
			t.Fatal(err)
		}
		yieldSL01Turn(t, f, "wait-input", []string{"inv-input"})
		parent, err := f.repo.GetRoot(ctx, f.parentRoot.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.repo.SetPaused(ctx, parent.ID, f.principal.SubjectID, parent.Revision, true); err != nil {
			t.Fatal(err)
		}
		batch := api.CollaborationBatch{
			ID: "batch-input", WorkspaceID: "ws", ConversationID: "child-conv",
			Receipts: []api.CollaborationReceipt{{ID: "rec-input", WorkspaceID: "ws", ConversationID: "child-conv", SessionID: "mem-input", InvocationID: "inv-input", SourceTurnID: "child-t1", Status: "input_required", Text: "need approval"}},
		}
		f.ack.batches = []api.CollaborationBatch{batch}
		f.ack.pending = true
		if _, err = f.auto.HandleBatch(ctx, f.principal, batch); f.chat.starts != 0 {
			t.Fatalf("paused parent resumed unexpectedly: starts=%d err=%v", f.chat.starts, err)
		}
		got, err := f.repo.GetDelegation(ctx, "inv-input")
		if err != nil || got.State != collaborationrun.DelegationWaitingInput {
			t.Fatalf("input_required state lost: %+v err=%v", got, err)
		}
	})

	t.Run("parent_authority_revoked_stops_member_and_blocks_resume", func(t *testing.T) {
		ctx := t.Context()
		f := newSL01Fixture(t)
		yieldSL01Turn(t, f, "wait-revoked", []string{"inv-1"})
		f.principals.err = errors.New("user deactivated")
		batch := api.CollaborationBatch{
			ID: "batch-revoked", WorkspaceID: "ws", ConversationID: "child-conv",
			Receipts: []api.CollaborationReceipt{{ID: "rec-rev", WorkspaceID: "ws", ConversationID: "child-conv", SessionID: "mem-1", InvocationID: "inv-1", SourceTurnID: "child-t1", Status: "ready", Text: "ok"}},
		}
		f.ack.batches = []api.CollaborationBatch{batch}
		f.ack.pending = true
		if _, err := f.auto.HandleBatch(ctx, f.principal, batch); err == nil || f.chat.starts != 0 {
			t.Fatalf("revoked owner resumed unexpectedly: starts=%d err=%v", f.chat.starts, err)
		}
	})
}

func TestSL01Drill4CrashRestartRecoveryAtThreeBoundaries(t *testing.T) {
	ctx := t.Context()
	f := newSL01Fixture(t)
	restarted := &roleAutoRuntime{
		repo: f.repo, service: f.auto.service, authority: f.auto.authority,
		ack: f.ack, conversations: f.chat, mainTargets: threadMainTarget{owner: f.principal.SubjectID},
	}

	f.ack.wait = &api.ThreadMemberWait{
		WaitID: "wait-restart", TurnID: "child-t1", ConversationID: "child-conv", WorkspaceID: "ws",
		ThreadSourceTurnID: "turn", WorkItemID: "work-1", ExecutionGeneration: 1, RequirementsRevision: 2,
		InvocationIDs: []string{"inv-1"}, State: "waiting",
	}
	if err := restarted.advanceNativeMain(ctx, f.memberRoot); err != nil {
		t.Fatal(err)
	}
	if err := restarted.reconcileThreadExecutions(ctx); err != nil {
		t.Fatal(err)
	}

	parentAfterYield, err := restarted.repo.GetRoot(ctx, f.parentRoot.ID)
	if err != nil || parentAfterYield.ActiveCount != 0 || parentAfterYield.State != collaborationrun.RootActive {
		t.Fatalf("parent exited early after restart: %+v err=%v", parentAfterYield, err)
	}
	pending, err := restarted.pendingNativeThreadWork(ctx, f.principal, parentAfterYield, f.chat.parent.Conversation)
	if err != nil || !pending {
		t.Fatalf("open wait lost after restart: pending=%v err=%v", pending, err)
	}

	batch := api.CollaborationBatch{
		ID: "batch-restart", WorkspaceID: "ws", ConversationID: "child-conv",
		Receipts: []api.CollaborationReceipt{{ID: "rec-restart", WorkspaceID: "ws", ConversationID: "child-conv", SessionID: "mem-1", InvocationID: "inv-1", SourceTurnID: "child-t1", Status: "ready", Text: "ok"}},
	}
	f.ack.batches = []api.CollaborationBatch{batch}
	f.ack.pending = true
	turnID := workspaceagent.StableTurnID(f.principal.SubjectID, "ws", "native-main-restart", workspaceagent.ConversationTypeAgentSession)
	if _, err = f.chat.SubmitCollaborationBatch(ctx, f.principal, batch, "native-main-restart"); err != nil {
		t.Fatal(err)
	}
	if err = restarted.repo.BindNativeCoordinator(ctx, collaborationrun.CoordinatorActivation{
		ID: "native-main-restart", RootID: f.memberRoot.ID, SessionID: "child-conv",
		InvocationID: "native-main-restart", Target: f.target, NativeTurnID: turnID,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = restarted.service.RegisterContinuation(ctx, f.principal, f.memberRoot.ID, batch.ID, []string{"inv-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(ctx, `UPDATE collaboration_coordinator_activations SET continuation_id=$1 WHERE id='native-main-restart'`, batch.ID); err != nil {
		t.Fatal(err)
	}
	parentAct, err := restarted.repo.Coordinator(ctx, f.memberRoot.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = restarted.confirmObservedNativeContinuation(ctx, f.principal, f.memberRoot, parentAct, f.chat); err != nil {
		t.Fatal(err)
	}
	if f.chat.starts != 1 {
		t.Fatalf("confirm after restart submitted duplicate turn: starts=%d", f.chat.starts)
	}
	cont, err := restarted.repo.GetContinuation(ctx, batch.ID)
	if err != nil || cont.State != collaborationrun.ContinuationSubmitted {
		t.Fatalf("continuation not confirmed after restart: %+v err=%v", cont, err)
	}
}
