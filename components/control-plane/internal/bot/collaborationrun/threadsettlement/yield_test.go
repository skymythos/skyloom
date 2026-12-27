package threadsettlement

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type yieldSpyRepo struct {
	spyRepo
	memberRootID   string
	activationID   string
	settledYield   *collaborationrun.SettleYieldedThreadInput
	resumePending  bool
	cancelledResID string
}

func (r *yieldSpyRepo) FindMemberRootForTurn(context.Context, string, string, string, string) (string, string, error) {
	if r.memberRootID == "" {
		return "", "", collaborationrun.ErrNotFound
	}
	return r.memberRootID, r.activationID, nil
}

func (r *yieldSpyRepo) SettleYieldedThreadExecution(_ context.Context, in collaborationrun.SettleYieldedThreadInput) error {
	copyIn := in
	r.settledYield = &copyIn
	r.execution.State = collaborationrun.ThreadTerminal
	r.execution.TerminalStatus = "yielded"
	r.completed++
	return nil
}

func (r *yieldSpyRepo) WaitResumePending(context.Context, string) (bool, error) {
	return r.resumePending, nil
}

func (r *yieldSpyRepo) CancelThreadWaitByResumeExecution(_ context.Context, execID, _ string) error {
	r.cancelledResID = execID
	return nil
}

func (r *spyRepo) FindMemberRootForTurn(context.Context, string, string, string, string) (string, string, error) {
	return "", "", collaborationrun.ErrNotFound
}

func (r *spyRepo) SettleYieldedThreadExecution(context.Context, collaborationrun.SettleYieldedThreadInput) error {
	return collaborationrun.ErrNotFound
}

func (r *spyRepo) WaitResumePending(context.Context, string) (bool, error) {
	return false, nil
}

func (r *spyRepo) CancelThreadWaitByResumeExecution(context.Context, string, string) error {
	return nil
}

type fakeWaitInspector struct {
	wait api.ThreadMemberWait
	err  error
}

func (f fakeWaitInspector) GetThreadMemberWait(context.Context, string, string, string, string) (api.ThreadMemberWait, error) {
	return f.wait, f.err
}

type fakeInspector struct {
	exec api.TurnExecution
	err  error
}

func (f fakeInspector) GetThreadTurnExecution(context.Context, string, string, string, string) (api.TurnExecution, error) {
	return f.exec, f.err
}

func baseYieldFixture() (collaborationrun.Root, collaborationrun.ThreadExecution, api.TurnExecution, api.ThreadMemberWait) {
	root := collaborationrun.Root{ID: "parent-root", OwnerUserID: "owner", WorkspaceID: "ws", ConversationID: "parent-conv", State: collaborationrun.RootActive, Limits: collaborationrun.Limits{BudgetMode: collaborationrun.BudgetNone}}
	exec := collaborationrun.ThreadExecution{
		ID: "exec-1", RootID: root.ID, OwnerUserID: "owner", WorkspaceID: "ws",
		ParentConversationID: "parent-conv", SourceTurnID: "src-1", ConversationID: "thread-1", TurnID: "turn-1",
		WorkItemID: "work-1", ExecutionGeneration: 2, RequirementsRevision: 3,
		Target: collaborationrun.ExecutionTarget{Kind: collaborationrun.TargetDevelopmentEnvironment, ID: "env-1", Generation: 7},
		State:  collaborationrun.ThreadAccepted, Revision: 2,
	}
	turnExec := api.TurnExecution{
		UserID: "owner", WorkspaceID: "ws", ConversationID: "thread-1", ThreadID: "thread-1",
		ParentConversationID: "parent-conv", ThreadSourceTurnID: "src-1", TurnID: "turn-1",
		WorkItemID: "work-1", ExecutionGeneration: 2, RequirementsRevision: 3,
		Status: "yielded", Revision: 4, RuntimeGeneration: 7, Usage: []api.TurnUsage{},
	}
	wait := api.ThreadMemberWait{
		WaitID: "wait-turn-1", TurnID: "turn-1", ConversationID: "thread-1", WorkspaceID: "ws",
		WorkItemID: "work-1", ExecutionGeneration: 2, RequirementsRevision: 3,
		InvocationIDs: []string{"inv-1"}, State: "waiting",
	}
	return root, exec, turnExec, wait
}

func TestSettleYieldedRequiresWaitRecordBeforeReleasingSlot(t *testing.T) {
	root, exec, turnExec, _ := baseYieldFixture()
	repo := &yieldSpyRepo{spyRepo: spyRepo{now: time.Now().UTC(), root: root, execution: exec}, memberRootID: "mem-root", activationID: "act-1"}
	settler := New(Config{
		Repo: repo,
		Authority: func(context.Context, string, string) (identity.Principal, error) {
			return identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}, nil
		},
		PinTarget: func(ctx context.Context, _ string, _ collaborationrun.ExecutionTarget) (context.Context, error) {
			return ctx, nil
		},
		Inspector:     fakeInspector{exec: turnExec},
		WaitInspector: fakeWaitInspector{err: workspaceagent.ErrNotFound},
		Stopper:       fakeStopper{proof: api.TurnStopped{Stopped: true, WorkspaceID: "ws", ConversationID: "thread-1", TurnID: "turn-1", RuntimeGeneration: 7, Status: "yielded"}},
	})
	err := settler.Advance(t.Context(), exec)
	se, ok := errors.AsType[*StageError](err)
	if !ok || se.Stage != StageVerifyWait || se.Code != "wait_record_missing" {
		t.Fatalf("Advance err = %v, want verify_wait/wait_record_missing", err)
	}
	if repo.completed != 0 || repo.settledYield != nil {
		t.Fatalf("slot released without wait record: completed=%d settled=%+v", repo.completed, repo.settledYield)
	}
}

func TestSettleYieldedCommitsWaitAndReleasesSlot(t *testing.T) {
	root, exec, turnExec, wait := baseYieldFixture()
	repo := &yieldSpyRepo{spyRepo: spyRepo{now: time.Now().UTC(), root: root, execution: exec}, memberRootID: "mem-root", activationID: "act-1"}
	settler := New(Config{
		Repo: repo,
		Authority: func(context.Context, string, string) (identity.Principal, error) {
			return identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}, nil
		},
		PinTarget: func(ctx context.Context, _ string, _ collaborationrun.ExecutionTarget) (context.Context, error) {
			return ctx, nil
		},
		Inspector:     fakeInspector{exec: turnExec},
		WaitInspector: fakeWaitInspector{wait: wait},
		Stopper:       fakeStopper{proof: api.TurnStopped{Stopped: true, WorkspaceID: "ws", ConversationID: "thread-1", TurnID: "turn-1", RuntimeGeneration: 7, Status: "yielded"}},
	})
	if err := settler.Advance(t.Context(), exec); err != nil {
		t.Fatalf("Advance err = %v", err)
	}
	if repo.completed != 1 || repo.settledYield == nil || repo.settledYield.MemberRootID != "mem-root" || repo.settledYield.WaitID != "wait-turn-1" {
		t.Fatalf("unexpected settlement: completed=%d settled=%+v", repo.completed, repo.settledYield)
	}
}

func TestWaitResumeUnstartedWaitsWhileResumePending(t *testing.T) {
	root, exec, _, _ := baseYieldFixture()
	exec.State = collaborationrun.ThreadDispatchIntent
	exec.StartKey = "wait-resume-inv-2"
	repo := &yieldSpyRepo{spyRepo: spyRepo{now: time.Now().UTC(), root: root, execution: exec}, resumePending: true}
	settler := New(Config{
		Repo: repo,
		Authority: func(context.Context, string, string) (identity.Principal, error) {
			return identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}, nil
		},
		PinTarget: func(ctx context.Context, _ string, _ collaborationrun.ExecutionTarget) (context.Context, error) {
			return ctx, nil
		},
		Inspector: fakeInspector{err: workspaceagent.ErrNotFound},
	})
	if err := settler.Advance(t.Context(), exec); err != nil {
		t.Fatalf("Advance err = %v", err)
	}
	if repo.completed != 0 {
		t.Fatalf("pending wait-resume prematurely marked never_started")
	}
	repo.resumePending = false
	if err := settler.Advance(t.Context(), exec); err != nil {
		t.Fatalf("Advance err = %v", err)
	}
	if repo.completed != 1 || repo.execution.TerminalStatus != "never_started" {
		t.Fatalf("expected never_started once resume no longer pending: completed=%d status=%q", repo.completed, repo.execution.TerminalStatus)
	}
	_ = json.RawMessage{}
}
