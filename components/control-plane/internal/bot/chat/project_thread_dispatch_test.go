package workspaceagent_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type dispatchPrincipals struct{ principal iam.Principal }

func (p dispatchPrincipals) ResolveActivePrincipal(context.Context, string) (iam.Principal, error) {
	return p.principal, nil
}
func dispatchTestRecord(id string) workspaceagent.DispatchRecordForTest {
	now := time.Now().UTC()
	return workspaceagent.DispatchRecordForTest{Operation: workspaceagent.ProjectThreadDispatchOperation{ProjectThreadDispatchRequest: workspaceagent.ProjectThreadDispatchRequest{WorkspaceID: "ws", ProjectID: "project", ParentConversationID: "main", WorkItemID: "work", OperationRevision: 1, Objective: "修复", AcceptanceCriteria: []string{"测试通过"}}, ID: id, OrganizationID: "org", UserID: "user", ThreadID: "thread", Revision: 1, RequestSHA256: "hash", Phase: "pending_capacity", CreatedAt: now, UpdatedAt: now}, InputSHA256: "input", AvailableAt: now}
}
func testDispatchRepository(t *testing.T, r workspaceagent.ProjectDispatchRepository) {
	t.Helper()
	ctx := t.Context()
	v := dispatchTestRecord("operation")
	got, err := r.CreateDispatch(ctx, v)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := r.CreateDispatch(ctx, v)
	if err != nil || replay.Operation.ID != got.Operation.ID {
		t.Fatalf("replay=%+v err=%v", replay, err)
	}
	changed := v
	changed.InputSHA256 = "other"
	if _, err = r.CreateDispatch(ctx, changed); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("mismatch=%v", err)
	}
	activeNext := v
	activeNext.Operation.ID = "active-next"
	activeNext.Operation.OperationRevision = 2
	activeNext.Operation.ExpectedRevision = 1
	if _, err = r.CreateDispatch(ctx, activeNext); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("active generation accepted=%v", err)
	}
	lease, err := r.ClaimDispatch(ctx, time.Now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.ClaimDispatch(ctx, time.Now(), time.Minute); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("double claim=%v", err)
	}
	// 租约过期后重启可领取同一操作；旧 fence 无法覆盖新持有者。
	replacement, err := r.ClaimDispatch(ctx, time.Now().Add(2*time.Minute), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.SaveDispatch(ctx, lease, lease.Operation.Revision, lease.Fence, true); !errors.Is(err, workspaceagent.ErrLeaseLost) {
		t.Fatalf("stale fence=%v", err)
	}
	replacement.Operation.Phase = "settled"
	settled, err := r.SaveDispatch(ctx, replacement, replacement.Operation.Revision, replacement.Fence, true)
	if err != nil {
		t.Fatal(err)
	}
	next := v
	next.Operation.ID = "next"
	next.Operation.OperationRevision = 2
	next.Operation.ExpectedRevision = settled.Operation.Revision
	if _, err = r.CreateDispatch(ctx, next); err != nil {
		t.Fatalf("next generation=%v", err)
	}
	list, err := r.ListDispatches(ctx, "user", "ws", "project", "main")
	if err != nil || len(list) != 2 {
		t.Fatalf("list=%d err=%v", len(list), err)
	}
}
func TestProjectDispatchMemoryDurabilityAndFence(t *testing.T) {
	testDispatchRepository(t, chattest.NewMemoryProjectDispatchRepository())
}
func TestProjectDispatchPostgresDurabilityAndFence(t *testing.T) {
	r, _, _, _ := newPostgresFixture(t, "dispatch")
	testDispatchRepository(t, r)
}
func TestProjectDispatchConcurrentIdentity(t *testing.T) {
	r := chattest.NewMemoryProjectDispatchRepository()
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if _, err := r.CreateDispatch(t.Context(), dispatchTestRecord("same")); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	values, err := r.ListDispatches(t.Context(), "user", "ws", "project", "main")
	if err != nil || len(values) != 1 {
		t.Fatalf("values=%v err=%v", values, err)
	}
}
func newDispatchFixture(t *testing.T, childRuntimes ...string) (*threadToolFixture, *chattest.MemoryProjectDispatchRepository, workspaceagent.ProjectThreadDispatchRequest) {
	t.Helper()
	f := newThreadToolFixture(t, childRuntimes...)
	r := chattest.NewMemoryProjectDispatchRepository()
	_ = f.app.SetProjectDispatch(r, dispatchPrincipals{f.principal})
	modes, _ := workspaceagent.NewActionModeService(f.repo)
	_ = f.app.SetActionModeService(modes)
	accepted, err := f.app.TurnsForTest().StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: f.turn.WorkspaceID, UserID: f.principal.SubjectID, ConversationID: f.turn.ConversationID, Text: "开始", IdempotencyKey: "parent-start", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, WorkMode: workspaceagent.WorkModeDefault})
	if err != nil {
		t.Fatal(err)
	}
	f.turn = accepted.Turn
	q := workspaceagent.ProjectThreadDispatchRequest{WorkspaceID: f.turn.WorkspaceID, ProjectID: f.repo.project.ID, ParentConversationID: f.turn.ConversationID, WorkItemID: "work-one", OperationRevision: 1, Objective: "修复流式转换", AcceptanceCriteria: []string{"覆盖异常流式测试"}, ExistingThreadID: f.repo.thread.ID}
	return f, r, q
}
func TestProjectDispatchSameBusinessIdentityAndScope(t *testing.T) {
	f, _, q := newDispatchFixture(t)
	first, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	q.RequestID = "new-call"
	q.ExpectedRevision = 99
	replay, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil || replay.ID != first.ID {
		t.Fatalf("replay=%+v err=%v", replay, err)
	}
	q.Objective = "不同目标"
	if _, err = f.app.DispatchProjectThread(t.Context(), f.principal, q); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("conflict=%v", err)
	}
	if _, err = f.app.GetProjectThreadDispatch(t.Context(), iam.Principal{SubjectID: "other", WorkspaceIDs: []string{q.WorkspaceID}}, q.WorkspaceID, q.ProjectID, q.ParentConversationID, q.WorkItemID, 1); err == nil {
		t.Fatal("cross-user access")
	}
}
func TestProjectDispatchPlanAndManagedApproval(t *testing.T) {
	f, r, q := newDispatchFixture(t)
	f.repo.Mu.Lock()
	turn := f.repo.Turns[f.turn.ID]
	turn.WorkMode = workspaceagent.WorkModePlan
	f.repo.Turns[f.turn.ID] = turn
	f.repo.Mu.Unlock()
	planned, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil || planned.Phase != "planned" {
		t.Fatalf("plan=%+v err=%v", planned, err)
	}
	if _, err = r.ClaimDispatch(t.Context(), time.Now(), time.Minute); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("plan runnable=%v", err)
	}
	f.repo.Mu.Lock()
	turn.WorkMode = workspaceagent.WorkModeDefault
	f.repo.Turns[f.turn.ID] = turn
	f.repo.Mu.Unlock()
	_, err = f.repo.UpdateConversationActionMode(t.Context(), f.principal.SubjectID, q.WorkspaceID, q.ParentConversationID, workspaceagent.ActionModeConfirmEach, 1)
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil || proposal.Phase != "awaiting_approval" {
		t.Fatalf("proposal=%+v err=%v", proposal, err)
	}
	if _, err = r.ClaimDispatch(t.Context(), time.Now(), time.Minute); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("approval runnable=%v", err)
	}
	decision := workspaceagent.ProjectThreadDispatchDecision{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, WorkItemID: q.WorkItemID, OperationRevision: 1, ExpectedRevision: proposal.Revision, RequestSHA256: "wrong", Decision: "approve"}
	if _, err = f.app.DecideProjectThreadDispatch(t.Context(), f.principal, decision); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("changed hash approval=%v", err)
	}
	decision.RequestSHA256 = proposal.RequestSHA256
	approved, err := f.app.DecideProjectThreadDispatch(t.Context(), f.principal, decision)
	if err != nil || approved.Phase != "pending_capacity" {
		t.Fatalf("approved=%+v err=%v", approved, err)
	}
	if _, err = r.ClaimDispatch(t.Context(), time.Now(), time.Minute); err != nil {
		t.Fatal(err)
	}
}

func TestProjectDispatchPostgresUserCommandsFenceAndReplay(t *testing.T) {
	r, _, _, _ := newPostgresFixture(t, "dispatch-user-command")
	f, _, q := newDispatchFixture(t)
	_ = f.app.SetProjectDispatch(r, dispatchPrincipals{f.principal})
	op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := r.ClaimDispatch(t.Context(), time.Now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	decision := workspaceagent.ProjectThreadDispatchDecision{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, WorkItemID: q.WorkItemID, OperationRevision: 1, ExpectedRevision: op.Revision, RequestSHA256: op.RequestSHA256, RequestID: "cancel-lost-response"}
	cancelled, err := f.app.CancelProjectThreadDispatch(t.Context(), f.principal, decision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.SaveDispatch(t.Context(), lease, lease.Operation.Revision, lease.Fence, true); !errors.Is(err, workspaceagent.ErrLeaseLost) {
		t.Fatalf("cancel failed to fence worker=%v", err)
	}
	replay, err := f.app.CancelProjectThreadDispatch(t.Context(), f.principal, decision)
	if err != nil || replay.Revision != cancelled.Revision {
		t.Fatalf("command replay=%+v err=%v", replay, err)
	}
	q.WorkItemID = "approval-after-claim"
	op, err = f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.PoolForTest().Exec(t.Context(), `UPDATE workspace_agent_project_dispatches SET available_at=now()+interval '1 hour' WHERE id=$1`, cancelled.ID)
	if err != nil {
		t.Fatal(err)
	}
	lease, err = r.ClaimDispatch(t.Context(), time.Now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	lease.Operation.Phase = "awaiting_approval"
	pending, err := r.SaveDispatch(t.Context(), lease, lease.Operation.Revision, lease.Fence, true)
	if err != nil {
		t.Fatal(err)
	}
	decision.WorkItemID = q.WorkItemID
	decision.ExpectedRevision = pending.Operation.Revision
	decision.RequestSHA256 = op.RequestSHA256
	decision.Decision = "approve"
	decision.RequestID = "approve-lost-response"
	approved, err := f.app.DecideProjectThreadDispatch(t.Context(), f.principal, decision)
	if err != nil || approved.Phase != "pending_capacity" {
		t.Fatalf("approve after fence=%+v err=%v", approved, err)
	}
	replay, err = f.app.DecideProjectThreadDispatch(t.Context(), f.principal, decision)
	if err != nil || replay.Revision != approved.Revision {
		t.Fatalf("approve replay=%+v err=%v", replay, err)
	}
	decision.Decision = "reject"
	if _, err = f.app.DecideProjectThreadDispatch(t.Context(), f.principal, decision); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("decision key different content=%v", err)
	}
}

func TestProjectDispatchReworkInheritsActualThreadConfiguration(t *testing.T) {
	f, store, q := newDispatchFixture(t)
	f.repo.thread.RuntimeID = "codex"
	f.repo.thread.Repositories = []api.ThreadRepository{{Path: "selected-repo"}}
	first, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	if first.RuntimeID != "codex" || len(first.Repositories) != 1 || first.Repositories[0] != "selected-repo" {
		t.Fatalf("wrong frozen scope=%+v", first)
	}
	record, _ := store.GetDispatch(t.Context(), first.ID)
	record.Operation.Phase = "settled"
	record, err = store.SaveDispatch(t.Context(), record, record.Operation.Revision, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	q.OperationRevision = 2
	q.ExpectedRevision = record.Operation.Revision
	q.ExistingThreadID = ""
	rework, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil || rework.ThreadID != first.ThreadID || rework.RuntimeID != "codex" || len(rework.Repositories) != 1 {
		t.Fatalf("rework=%+v err=%v", rework, err)
	}
	q.WorkItemID = "other-work"
	q.OperationRevision = 1
	q.ExpectedRevision = 0
	q.ExistingThreadID = f.repo.thread.ID
	q.RuntimeID = "claude"
	if _, err = f.app.DispatchProjectThread(t.Context(), f.principal, q); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("wrong runtime accepted=%v", err)
	}
	q.RuntimeID = ""
	q.Repositories = []string{}
	if _, err = f.app.DispatchProjectThread(t.Context(), f.principal, q); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("wrong repository scope accepted=%v", err)
	}
}

func TestProjectDispatchInputBoundsAndVisibleProposals(t *testing.T) {
	f, _, q := newDispatchFixture(t)
	for _, mutate := range []func(*workspaceagent.ProjectThreadDispatchRequest){func(v *workspaceagent.ProjectThreadDispatchRequest) { v.WorkItemID = "bad\x00id" }, func(v *workspaceagent.ProjectThreadDispatchRequest) { v.OperationRevision = 0 }, func(v *workspaceagent.ProjectThreadDispatchRequest) { v.AcceptanceCriteria = nil }, func(v *workspaceagent.ProjectThreadDispatchRequest) { v.AcceptanceCriteria = []string{" "} }, func(v *workspaceagent.ProjectThreadDispatchRequest) { v.RuntimeID = "unknown" }, func(v *workspaceagent.ProjectThreadDispatchRequest) { v.Repositories = []string{"repo", "repo"} }, func(v *workspaceagent.ProjectThreadDispatchRequest) { v.Objective = " " }} {
		invalid := q
		mutate(&invalid)
		if _, err := f.app.DispatchProjectThread(t.Context(), f.principal, invalid); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("invalid accepted: %+v err=%v", invalid, err)
		}
	}
	_, err := f.repo.UpdateConversationActionMode(t.Context(), f.principal.SubjectID, q.WorkspaceID, q.ParentConversationID, workspaceagent.ActionModeConfirmEach, 1)
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	values, err := f.app.ListProjectThreadDispatches(t.Context(), f.principal, q.WorkspaceID, q.ProjectID, q.ParentConversationID)
	if err != nil || len(values) != 1 || values[0].ID != proposal.ID || values[0].Phase != "awaiting_approval" {
		t.Fatalf("proposal list=%+v err=%v", values, err)
	}
	decision := workspaceagent.ProjectThreadDispatchDecision{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, WorkItemID: q.WorkItemID, OperationRevision: 1, ExpectedRevision: proposal.Revision, RequestSHA256: proposal.RequestSHA256, Decision: "reject"}
	rejected, err := f.app.DecideProjectThreadDispatch(t.Context(), f.principal, decision)
	if err != nil || rejected.Phase != "rejected" {
		t.Fatalf("rejected=%+v err=%v", rejected, err)
	}
}

func TestProjectDispatchFreezesEmptyRepositoriesAndRejectsCombinedBudget(t *testing.T) {
	f, _, repo, q := dispatchRecoveryFixture(t)
	q.ExistingThreadID = ""
	repo.missingThread = true
	repo.project.Repositories = nil
	op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	if op.Repositories == nil || len(op.Repositories) != 0 {
		t.Fatalf("empty repository scope not frozen=%+v", op.Repositories)
	}
	q.WorkItemID = "oversized"
	q.Objective = strings.Repeat("a", 30000)
	q.Context = strings.Repeat("b", 4000)
	if _, err = f.app.DispatchProjectThread(t.Context(), f.principal, q); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("combined budget accepted=%v", err)
	}
}

// 长执行仅被轮询而没有业务进展时，之前快照的取消 CAS 应保持有效。
func TestProjectDispatchPostgresRunningPollKeepsUserRevision(t *testing.T) {
	pg, _, _, _ := newPostgresFixture(t, "dispatch-poll-revision")
	f, _, repo, q := dispatchRecoveryFixture(t)
	if err := f.app.SetProjectDispatch(pg, dispatchPrincipals{f.principal}); err != nil {
		t.Fatal(err)
	}
	op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	advance := func() {
		t.Helper()
		// 固定过去时刻，避免数据库与宿主机时钟偏差把测试租约判为未到期。
		if _, e := pg.PoolForTest().Exec(t.Context(), `UPDATE workspace_agent_project_dispatches SET available_at='epoch'::timestamptz WHERE id=$1`, op.ID); e != nil {
			t.Fatal(e)
		}
		if e := f.app.ReconcileProjectDispatches(t.Context()); e != nil {
			t.Fatal(e)
		}
	}
	for range 3 {
		advance()
	}
	observed, err := pg.GetDispatch(t.Context(), op.ID)
	if err != nil || observed.Operation.Phase != "accepted" {
		t.Fatalf("accepted=%+v err=%v", observed, err)
	}
	repo.Mu.Lock()
	turn := repo.Turns[observed.Operation.TurnID]
	turn.Status = workspaceagent.TurnRunning
	repo.Turns[turn.ID] = turn
	repo.Mu.Unlock()
	for range 2 {
		advance()
		current, e := pg.GetDispatch(t.Context(), op.ID)
		if e != nil {
			t.Fatal(e)
		}
		if current.Operation.Revision != observed.Operation.Revision || !current.Operation.UpdatedAt.Equal(observed.Operation.UpdatedAt) {
			t.Fatalf("poll changed public fact: before=%+v after=%+v", observed.Operation, current.Operation)
		}
	}
	cancelled, err := f.app.CancelProjectThreadDispatch(t.Context(), f.principal, workspaceagent.ProjectThreadDispatchDecision{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, WorkItemID: q.WorkItemID, OperationRevision: 1, ExpectedRevision: observed.Operation.Revision, RequestSHA256: observed.Operation.RequestSHA256})
	if err != nil || cancelled.Phase != "cancel_requested" || cancelled.Revision != observed.Operation.Revision+1 {
		t.Fatalf("observed cancel rejected=%+v err=%v", cancelled, err)
	}
}
func TestProjectDispatchMemoryPollDoesNotAdvanceBusinessClock(t *testing.T) {
	r := chattest.NewMemoryProjectDispatchRepository()
	value := dispatchTestRecord("poll-clock")
	if _, err := r.CreateDispatch(t.Context(), value); err != nil {
		t.Fatal(err)
	}
	lease, err := r.ClaimDispatch(t.Context(), time.Now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := r.SaveDispatch(t.Context(), lease, lease.Operation.Revision, lease.Fence, true)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Operation.Revision != value.Operation.Revision || !saved.Operation.UpdatedAt.Equal(value.Operation.UpdatedAt) {
		t.Fatalf("internal poll changed business clock: %+v", saved)
	}
	lease, err = r.ClaimDispatch(t.Context(), time.Now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	lease.Operation.FailureCode = "offline"
	saved, err = r.SaveDispatch(t.Context(), lease, lease.Operation.Revision, lease.Fence, true)
	if err != nil || saved.Operation.Revision != value.Operation.Revision+1 {
		t.Fatalf("new failure fact did not advance revision=%+v err=%v", saved, err)
	}
}
