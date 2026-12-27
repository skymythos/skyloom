package application

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun/threadsettlement"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"
	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"
)

func installRealEmployeeInstructions(t *testing.T, w *threadWorkRunnerFixture) {
	t.Helper()
	if _, err := w.pool.Exec(t.Context(), employee.SchemaSQL); err != nil {
		t.Fatal(err)
	}
	employees := employee.New(employee.Config{Store: employee.NewPostgresStore(w.pool)})
	backend, err := recordstest.New(recordstest.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	memStore := memstore.New()
	learning, err := employeelearning.New(employeelearning.Config{
		Memory:    memStore,
		Records:   backend,
		Employees: employees,
		Sources:   &methodSourceFixture{},
		Distiller: memorytest.NativeDistiller(memStore, methodDraftFixture{}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = w.runner.app.SetInstructionResolver(employeeInstructions{
		base:      chatInstructionResolver{personal: personalInstructionsFixture{}, skills: systemSkillsFixture{}},
		employees: employees,
		learning:  learning,
	}); err != nil {
		t.Fatal(err)
	}
}

type failingInstructionResolver struct {
	err error
}

func (f failingInstructionResolver) ResolveInstructions(context.Context, iam.Principal, string, workspaceagent.ConversationType) ([]workspaceagent.InstructionSource, error) {
	return nil, f.err
}

func waitRunnerTurnStatus(t *testing.T, w *threadWorkRunnerFixture, conversationID, turnID string, want workspaceagent.TurnStatus) {
	t.Helper()
	threadWorkEventually(t, func() bool {
		detail, err := w.runner.app.GetConversationEvidence(t.Context(), w.runner.owner, "workspace", conversationID)
		if err != nil {
			return false
		}
		for _, turn := range detail.Turns {
			if turn.ID == turnID && turn.Status == want {
				return true
			}
		}
		return false
	})
}

func TestSL02EmployeeInstructionsRegressionSucceededAndFailed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		prompt string
		want   string
	}{
		{name: "succeeded", prompt: "return actual fixture usage", want: "succeeded"},
		{name: "failed", prompt: "[thread-work:fail] child", want: "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newThreadWorkRunnerFixture(t)
			installRealEmployeeInstructions(t, w)
			child := w.submit(w.seed.First.ID, "sl02-"+tc.name, tc.prompt, w.source.Turn.ID)
			waitRunnerTurnStatus(t, w, child.Conversation.ID, child.Turn.ID, workspaceagent.TurnStatus(tc.want))
			incomplete := iam.Principal{SubjectID: w.runner.owner.SubjectID, WorkspaceIDs: []string{"workspace"}}
			if _, err := w.runner.app.GetConversation(t.Context(), incomplete, "workspace", child.Conversation.ID); !errors.Is(err, employee.ErrForbidden) {
				t.Fatalf("incomplete principal GetConversation err = %v, want employee.ErrForbidden", err)
			}
			if err := w.auto.reconcileThreadExecutions(t.Context()); err != nil {
				t.Fatal(err)
			}
			value := w.execution()
			if value.State != collaborationrun.ThreadTerminal || value.TerminalStatus != tc.want {
				t.Fatalf("settled = %+v, want terminal/%s", value, tc.want)
			}
			w.slots(0)
			if err := w.auto.reconcileThreadExecutions(t.Context()); err != nil {
				t.Fatal(err)
			}
			w.slots(0)
			w.finishMother()
		})
	}
}

func TestSL02InstructionResolverOutageDoesNotBlockSettlement(t *testing.T) {
	w := newThreadWorkRunnerFixture(t)
	child := w.submit(w.seed.First.ID, "sl02-outage", "return actual fixture usage", w.source.Turn.ID)
	waitRunnerTurnStatus(t, w, child.Conversation.ID, child.Turn.ID, workspaceagent.TurnSucceeded)
	if err := w.runner.app.SetInstructionResolver(failingInstructionResolver{err: errors.New("memory service down")}); err != nil {
		t.Fatal(err)
	}
	if err := w.auto.reconcileThreadExecutions(t.Context()); err != nil {
		t.Fatal(err)
	}
	value := w.execution()
	if value.State != collaborationrun.ThreadTerminal || value.TerminalStatus != "succeeded" {
		t.Fatalf("execution = %+v, want terminal/succeeded", value)
	}
	w.slots(0)
	installRealEmployeeInstructions(t, w)
	w.finishMother()
}

type sl02FaultAck struct {
	*workspaceagent.LocalConversationRepository
	failWaitCount atomic.Int32
	genOverride   atomic.Uint64
	flipStatus    atomic.Bool
	inspectCalls  atomic.Int32
}

func (f *sl02FaultAck) GetThreadTurnExecution(ctx context.Context, user, ws, conv, turn string) (api.TurnExecution, error) {
	n := f.inspectCalls.Add(1)
	exec, err := f.LocalConversationRepository.GetThreadTurnExecution(ctx, user, ws, conv, turn)
	if err != nil {
		return exec, err
	}
	if gen := f.genOverride.Load(); gen != 0 {
		exec.RuntimeGeneration = gen
	}
	if f.flipStatus.Load() && n%2 == 0 {
		exec.Status = "failed"
	}
	return exec, nil
}

func (f *sl02FaultAck) WaitThreadTurnStopped(ctx context.Context, user, ws, conv, turn string) (api.TurnStopped, error) {
	if f.failWaitCount.Load() > 0 {
		f.failWaitCount.Add(-1)
		return api.TurnStopped{}, context.DeadlineExceeded
	}
	return f.LocalConversationRepository.WaitThreadTurnStopped(ctx, user, ws, conv, turn)
}

func TestSL02FaultMatrixWaitDelayGenerationMismatchBackoffConcurrencyAndRevocation(t *testing.T) {
	t.Run("wait-delay-and-retry", func(t *testing.T) {
		w := newThreadWorkRunnerFixture(t)
		child := w.submit(w.seed.First.ID, "sl02-wait-delay", "return actual fixture usage", w.source.Turn.ID)
		waitRunnerTurnStatus(t, w, child.Conversation.ID, child.Turn.ID, workspaceagent.TurnSucceeded)
		fault := &sl02FaultAck{LocalConversationRepository: w.runner.local}
		fault.failWaitCount.Store(1)
		w.auto.ack = fault
		if err := w.auto.reconcileThreadExecutions(t.Context()); err == nil {
			t.Fatal("expected wait timeout on first pass")
		}
		mid := w.execution()
		if mid.State == collaborationrun.ThreadTerminal || mid.LastStage != threadsettlement.StageWaitStopped || mid.LastError != "stage_timeout" {
			t.Fatalf("unexpected diagnostic after wait timeout: %+v", mid)
		}
		w.slots(1)
		if err := w.auto.reconcileThreadExecutions(t.Context()); err != nil {
			t.Fatal(err)
		}
		if w.execution().State != collaborationrun.ThreadTerminal {
			t.Fatal("did not settle after wait recovered")
		}
		w.slots(0)
		w.finishMother()
	})

	t.Run("generation-mismatch-zero-deduction", func(t *testing.T) {
		w := newThreadWorkRunnerFixture(t)
		child := w.submit(w.seed.First.ID, "sl02-gen-mismatch", "return actual fixture usage", w.source.Turn.ID)
		waitRunnerTurnStatus(t, w, child.Conversation.ID, child.Turn.ID, workspaceagent.TurnSucceeded)
		fault := &sl02FaultAck{LocalConversationRepository: w.runner.local}
		fault.genOverride.Store(99)
		w.auto.ack = fault
		err := w.auto.reconcileThreadExecutions(t.Context())
		if !errors.Is(err, collaborationrun.ErrExecutionUnverifiable) {
			t.Fatalf("error = %v, want ErrExecutionUnverifiable", err)
		}
		mid := w.execution()
		if mid.State == collaborationrun.ThreadTerminal || mid.NextObserveAt == nil {
			t.Fatalf("generation mismatch settled or missed backoff: %+v", mid)
		}
		w.slots(1)
		w.finishMother()
	})

	t.Run("post-exit-mismatch-backoff-and-recovery", func(t *testing.T) {
		w := newThreadWorkRunnerFixture(t)
		child := w.submit(w.seed.First.ID, "sl02-post-exit", "return actual fixture usage", w.source.Turn.ID)
		waitRunnerTurnStatus(t, w, child.Conversation.ID, child.Turn.ID, workspaceagent.TurnSucceeded)
		fault := &sl02FaultAck{LocalConversationRepository: w.runner.local}
		fault.flipStatus.Store(true)
		w.auto.ack = fault
		err := w.auto.reconcileThreadExecutions(t.Context())
		if !errors.Is(err, collaborationrun.ErrExecutionUnverifiable) {
			t.Fatalf("error = %v, want ErrExecutionUnverifiable", err)
		}
		mid := w.execution()
		if mid.LastStage != threadsettlement.StageVerifyPostExit || mid.NextObserveAt == nil {
			t.Fatalf("expected post-exit backoff diagnostic, got %+v", mid)
		}
		beforeCalls := fault.inspectCalls.Load()
		if err = w.auto.reconcileThreadExecutions(t.Context()); err != nil || fault.inspectCalls.Load() != beforeCalls {
			t.Fatalf("backoff window did not defer RPC: err=%v calls %d->%d", err, beforeCalls, fault.inspectCalls.Load())
		}
		fault.flipStatus.Store(false)
		if _, err = w.pool.Exec(t.Context(), `UPDATE collaboration_thread_executions SET next_observe_at = clock_timestamp() - interval '1 second' WHERE id=$1`, mid.ID); err != nil {
			t.Fatal(err)
		}
		if err = w.auto.reconcileThreadExecutions(t.Context()); err != nil {
			t.Fatal(err)
		}
		if w.execution().State != collaborationrun.ThreadTerminal {
			t.Fatal("did not recover after backoff elapsed")
		}
		w.slots(0)
		w.finishMother()
	})

	t.Run("dual-worker-concurrent-settlement", func(t *testing.T) {
		w := newThreadWorkRunnerFixture(t)
		child := w.submit(w.seed.First.ID, "sl02-dual-worker", "return actual fixture usage", w.source.Turn.ID)
		waitRunnerTurnStatus(t, w, child.Conversation.ID, child.Turn.ID, workspaceagent.TurnSucceeded)
		value := w.execution()
		var wg sync.WaitGroup
		errs := make(chan error, 2)
		for range 2 {
			wg.Go(func() {
				errs <- w.auto.advanceThreadExecution(t.Context(), value)
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("concurrent settlement failed: %v", err)
			}
		}
		w.slots(0)
		settled := w.execution()
		if err := w.auto.repo.CompleteThreadExecution(t.Context(), settled.ID, settled.Revision, "failed", json.RawMessage(`[]`)); !errors.Is(err, collaborationrun.ErrIdempotencyConflict) {
			t.Fatalf("conflicting replay error = %v, want ErrIdempotencyConflict", err)
		}
		w.finishMother()
	})

	t.Run("revocation-transitions-to-reclaim", func(t *testing.T) {
		w := newThreadWorkRunnerFixture(t)
		child := w.submit(w.seed.First.ID, "sl02-revoked", "[thread-work:hold] child", w.source.Turn.ID)
		w.marker(child.Turn.ID, "started")
		w.slots(1)
		revoked := w.auto.authority
		revoked.principals = &autoPrincipals{err: iam.ErrAuthenticationFailed}
		revoked.users = &autoUsers{user: iam.User{Status: iam.UserDeactivated}}
		w.auto.authority = revoked
		value := w.execution()
		if err := w.auto.advanceThreadExecution(t.Context(), value); err != nil {
			t.Fatal(err)
		}
		root, err := w.auto.repo.GetRoot(t.Context(), w.root.ID)
		if err != nil || root.State != collaborationrun.RootCancelling {
			t.Fatalf("root after revocation = %+v, %v", root, err)
		}
		w.marker(child.Turn.ID, "cancel")
		w.release(child.Turn.ID)
		w.drain()
		if w.execution().TerminalStatus != "canceled" {
			t.Fatalf("revoked execution status = %s, want canceled", w.execution().TerminalStatus)
		}
		w.slots(0)
		w.finishMother()
	})
}

func driveSL02ProjectDispatch(t *testing.T, w *threadWorkRunnerFixture, workItemID string, opRev uint64) workspaceagent.ProjectThreadDispatchOperation {
	t.Helper()
	var op workspaceagent.ProjectThreadDispatchOperation
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if err := w.runner.app.ReconcileProjectDispatches(t.Context()); err != nil && !errors.Is(err, workspaceagent.ErrNotFound) {
			t.Logf("ReconcileProjectDispatches: %v", err)
		}
		got, err := w.runner.app.GetProjectThreadDispatch(t.Context(), w.runner.owner, w.root.WorkspaceID, w.seed.Project.ID, w.seed.Main.ID, workItemID, opRev)
		if err == nil {
			op = got
			if op.TurnID != "" && op.ThreadID != "" {
				return op
			}
		}
		timer := time.NewTimer(25 * time.Millisecond)
		<-timer.C
	}
	t.Fatalf("project dispatch %s rev %d did not admit: last=%+v", workItemID, opRev, op)
	return op
}

func TestSL02RealProjectDispatchReworkBindingAndLegacyCorroboration(t *testing.T) {
	w := newThreadWorkRunnerFixtureWithSetup(t, func(f *projectThreadRunnerFixture) { seedReclamationIdentity(t, f) })
	modes, err := workspaceagent.NewActionModeService(w.runner.local)
	if err != nil {
		t.Fatal(err)
	}
	if err = w.runner.app.SetActionModeService(modes); err != nil {
		t.Fatal(err)
	}
	if err = w.runner.app.SetProjectDispatch(w.runner.local.PostgresRepository, w.runner.identities); err != nil {
		t.Fatal(err)
	}

	q1 := workspaceagent.ProjectThreadDispatchRequest{
		WorkspaceID:          w.root.WorkspaceID,
		ProjectID:            w.seed.Project.ID,
		ParentConversationID: w.seed.Main.ID,
		SourceTurnID:         w.source.Turn.ID,
		WorkItemID:           "sl02-rework",
		OperationRevision:    1,
		Title:                "SL02 首轮失败与返工",
		Objective:            "首轮执行 [thread-work:fail]",
		AcceptanceCriteria:   []string{"验证退出与补证"},
	}
	if _, err = w.runner.app.DispatchProjectThread(t.Context(), w.runner.owner, q1); err != nil {
		t.Fatal(err)
	}
	op1 := driveSL02ProjectDispatch(t, w, q1.WorkItemID, q1.OperationRevision)
	waitRunnerTurnStatus(t, w, op1.ThreadID, op1.TurnID, workspaceagent.TurnFailed)
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		_ = w.runner.app.ReconcileProjectDispatches(t.Context())
		if got, gErr := w.runner.app.GetProjectThreadDispatch(t.Context(), w.runner.owner, w.root.WorkspaceID, w.seed.Project.ID, w.seed.Main.ID, q1.WorkItemID, q1.OperationRevision); gErr == nil {
			op1 = got
			if op1.Phase == "settled" {
				break
			}
		}
		timer := time.NewTimer(25 * time.Millisecond)
		<-timer.C
	}
	if op1.Phase != "settled" {
		t.Fatalf("op1 did not settle: %+v", op1)
	}

	q2 := q1
	q2.OperationRevision = 2
	q2.ExpectedRevision = op1.Revision
	q2.ExistingThreadID = op1.ThreadID
	q2.Objective = "返工通过"
	if _, err = w.runner.app.DispatchProjectThread(t.Context(), w.runner.owner, q2); err != nil {
		t.Fatal(err)
	}
	op2 := driveSL02ProjectDispatch(t, w, q2.WorkItemID, q2.OperationRevision)
	waitRunnerTurnStatus(t, w, op2.ThreadID, op2.TurnID, workspaceagent.TurnSucceeded)
	if op1.ThreadID != op2.ThreadID || op1.TurnID == op2.TurnID {
		t.Fatalf("expected rework on same thread: op1=%+v op2=%+v", op1, op2)
	}

	pending, err := w.auto.repo.PendingThreadExecutions(t.Context(), "")
	if err != nil || len(pending) != 2 {
		t.Fatalf("pending = %d, %v", len(pending), err)
	}
	byTurn := map[string]collaborationrun.ThreadExecution{}
	for _, item := range pending {
		byTurn[item.TurnID] = item
	}
	exec1, exec2 := byTurn[op1.TurnID], byTurn[op2.TurnID]
	if exec1.WorkItemID != "sl02-rework" || exec1.ExecutionGeneration != 1 || exec1.RequirementsRevision == 0 {
		t.Fatalf("new dispatch 1 missing frozen work binding: %+v", exec1)
	}
	if exec2.WorkItemID != "sl02-rework" || exec2.ExecutionGeneration != 2 || exec2.RequirementsRevision == 0 {
		t.Fatalf("new dispatch 2 missing frozen work binding: %+v", exec2)
	}

	if _, err = w.pool.Exec(t.Context(), `UPDATE collaboration_thread_executions SET work_item_id='', execution_generation=0, requirements_revision=0 WHERE root_id=$1`, w.root.ID); err != nil {
		t.Fatal(err)
	}
	missing := collaborationrun.ThreadExecution{
		ID:                   "thread-exec-missing-accepted",
		RootID:               w.root.ID,
		OwnerUserID:          w.runner.owner.SubjectID,
		WorkspaceID:          w.root.WorkspaceID,
		ParentConversationID: w.seed.Main.ID,
		SourceTurnID:         w.source.Turn.ID,
		ConversationID:       op1.ThreadID,
		TurnID:               "missing-turn-id",
		StartKey:             "missing-start-key",
		RequestDigest:        roleAutoDigest("missing"),
		Target:               collaborationrun.ExecutionTarget{Kind: collaborationrun.TargetDevelopmentEnvironment, ID: "thread-fixture-env", Generation: 7},
	}
	registeredMissing, err := w.auto.repo.RegisterThreadExecution(t.Context(), missing)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.auto.repo.MarkThreadExecution(t.Context(), registeredMissing.ID, registeredMissing.Revision, collaborationrun.ThreadAccepted); err != nil {
		t.Fatal(err)
	}
	w.slots(3)

	legacyPending, err := w.auto.repo.PendingThreadExecutions(t.Context(), "")
	if err != nil || len(legacyPending) != 3 {
		t.Fatalf("legacyPending = %d, %v", len(legacyPending), err)
	}
	for _, item := range legacyPending {
		if item.ID == registeredMissing.ID {
			continue
		}
		ev, gErr := w.runner.local.GetThreadTurnExecution(t.Context(), w.runner.owner.SubjectID, item.WorkspaceID, item.ConversationID, item.TurnID)
		if gErr != nil {
			t.Fatal(gErr)
		}
		binding, cErr := w.runner.app.CorroborateThreadExecutionWork(t.Context(), w.runner.owner, item.WorkspaceID, item.ParentConversationID, item.ConversationID, item.SourceTurnID, item.TurnID, item.StartKey)
		if cErr != nil {
			t.Fatal(cErr)
		}
		wantGen, wantStatus := uint64(1), "failed"
		if item.TurnID == op2.TurnID {
			wantGen, wantStatus = 2, "succeeded"
		}
		if binding.WorkItemID != "sl02-rework" || binding.ExecutionGeneration != wantGen || ev.Status != wantStatus {
			t.Fatalf("preflight mismatch for %s: binding=%+v ev=%+v", item.TurnID, binding, ev)
		}
		unchanged, rErr := w.auto.repo.ThreadExecution(t.Context(), item.ID)
		if rErr != nil || unchanged.State == collaborationrun.ThreadTerminal || unchanged.WorkItemID != "" {
			t.Fatalf("preflight mutated execution row: %+v, %v", unchanged, rErr)
		}
	}

	reconcileErr := w.auto.reconcileThreadExecutions(t.Context())
	if !errors.Is(reconcileErr, collaborationrun.ErrExecutionUnverifiable) {
		t.Fatalf("expected missing accepted turn error, got %v", reconcileErr)
	}
	w.slots(1)
	settled1, err := w.auto.repo.ThreadExecution(t.Context(), exec1.ID)
	if err != nil || settled1.State != collaborationrun.ThreadTerminal || settled1.TerminalStatus != "failed" || settled1.WorkItemID != "sl02-rework" || settled1.ExecutionGeneration != 1 || settled1.RequirementsRevision == 0 {
		t.Fatalf("settled1 = %+v, %v", settled1, err)
	}
	settled2, err := w.auto.repo.ThreadExecution(t.Context(), exec2.ID)
	if err != nil || settled2.State != collaborationrun.ThreadTerminal || settled2.TerminalStatus != "succeeded" || settled2.WorkItemID != "sl02-rework" || settled2.ExecutionGeneration != 2 || settled2.RequirementsRevision == 0 {
		t.Fatalf("settled2 = %+v, %v", settled2, err)
	}
	kept, err := w.auto.repo.ThreadExecution(t.Context(), registeredMissing.ID)
	if err != nil || kept.State != collaborationrun.ThreadAccepted || kept.LastStage != threadsettlement.StageInspectTurn || kept.LastError != "accepted_turn_missing" {
		t.Fatalf("kept = %+v, %v", kept, err)
	}

	if err = w.auto.reconcileThreadExecutions(t.Context()); err != nil {
		t.Fatalf("deferred replay error = %v, want nil", err)
	}
	w.slots(1)
	w.finishMother()
}
