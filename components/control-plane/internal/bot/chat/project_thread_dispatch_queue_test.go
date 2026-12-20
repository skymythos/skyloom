package workspaceagent_test

import (
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 新指令先持久化，不等待现有长执行；队列版本必须按顺序准入，不能跳过未知副作用。
func TestProjectDispatchQueuesRelatedWorkInSameOpenThread(t *testing.T) {
	for _, backend := range []string{"memory", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			f, memory, q := newDispatchFixture(t)
			var store workspaceagent.ProjectDispatchRepository = memory
			if backend == "postgres" {
				postgres, _, _, _ := newPostgresFixture(t, "thread-followup-queue")
				store = postgres
				if err := f.app.SetProjectDispatch(store, dispatchPrincipals{f.principal}); err != nil {
					t.Fatal(err)
				}
			}
			verifyProjectThreadFollowupQueue(t, f, store, q)
		})
	}
}

func verifyProjectThreadFollowupQueue(t *testing.T, f *threadToolFixture, store workspaceagent.ProjectDispatchRepository, q workspaceagent.ProjectThreadDispatchRequest) {
	t.Helper()
	first, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	firstRecord := setQueuedDispatchPhase(t, store, first.ID, "accepted")
	q.OperationRevision, q.ExpectedRevision = 2, firstRecord.Operation.Revision
	q.Objective += "，追加覆盖取消场景"
	second, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil || second.ThreadID != first.ThreadID || second.Phase != "pending_capacity" {
		t.Fatalf("follow-up not queued in existing Thread: %+v %v", second, err)
	}
	q.OperationRevision, q.ExpectedRevision = 3, second.Revision
	third, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil || third.ThreadID != first.ThreadID {
		t.Fatalf("third follow-up not queued: %+v %v", third, err)
	}
	for _, phase := range []string{"accepted", "admission_unknown"} {
		setQueuedDispatchPhase(t, store, first.ID, phase)
		verifyDispatchQueueBlocked(t, f, store, second.ID)
		verifyDispatchQueueBlocked(t, f, store, third.ID)
	}
	setQueuedDispatchPhase(t, store, first.ID, "settled")
	r, _ := store.GetDispatch(t.Context(), second.ID)
	if ready, err := f.app.DispatchPredecessorsReadyForTest(t.Context(), f.principal, &r); err != nil || !ready {
		t.Fatalf("second never released: ready=%v err=%v", ready, err)
	}
	verifyDispatchQueueBlocked(t, f, store, third.ID)
	setQueuedDispatchPhase(t, store, second.ID, "cancelled")
	r, _ = store.GetDispatch(t.Context(), third.ID)
	if ready, err := f.app.DispatchPredecessorsReadyForTest(t.Context(), f.principal, &r); err != nil || !ready {
		t.Fatalf("third never released: ready=%v err=%v", ready, err)
	}
}

func verifyDispatchQueueBlocked(t *testing.T, f *threadToolFixture, store workspaceagent.ProjectDispatchRepository, id string) {
	t.Helper()
	r, err := store.GetDispatch(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	scope := workspaceagent.ProjectThreadScopeForTest(workspaceagent.TestProjectThreadScope{Project: f.repo.project, Conversation: workspaceagent.Conversation{ID: f.turn.ConversationID}})
	if err = f.app.AdmitProjectDispatchForTest(t.Context(), f.principal, &r, f.turn, scope); err != nil {
		t.Fatal(err)
	}
	if r.Operation.FailureCode != "prior_operation_waiting" || r.Submission != nil || r.Operation.Phase != "pending_capacity" {
		t.Fatalf("queued work entered execution before predecessor: %+v", r)
	}
}

func setQueuedDispatchPhase(t *testing.T, store workspaceagent.ProjectDispatchRepository, id, phase string) workspaceagent.DispatchRecordForTest {
	t.Helper()
	r, err := store.GetDispatch(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	r.Operation.Phase = phase
	r, err = store.SaveDispatch(t.Context(), r, r.Operation.Revision, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestProjectDispatchFollowupStartsOnlyAfterOriginalExecutionSettles(t *testing.T) {
	f, store, repo, q := dispatchRecoveryFixture(t)
	first, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		advanceDispatch(t, f, store, first.ID)
	}
	old, _ := store.GetDispatch(t.Context(), first.ID)
	q.OperationRevision, q.ExpectedRevision = 2, old.Operation.Revision
	second, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := store.GetDispatch(t.Context(), second.ID)
	advanceQueuedDispatchRecord(t, f, store, &r)
	if repo.submitCalls != 1 || repo.thread.OperationRevision != 1 || r.Operation.FailureCode != "prior_operation_waiting" {
		t.Fatalf("second execution overlapped: %+v submits=%d", r.Operation, repo.submitCalls)
	}
	repo.Mu.Lock()
	turn := repo.Turns[old.Operation.TurnID]
	turn.Status = workspaceagent.TurnSucceeded
	repo.Turns[turn.ID] = turn
	repo.Mu.Unlock()
	advanceQueuedDispatchRecord(t, f, store, &old)
	for range 3 {
		advanceQueuedDispatchRecord(t, f, store, &r)
	}
	if old.Operation.Phase != "settled" || r.Operation.Phase != "accepted" || repo.submitCalls != 2 || repo.thread.OperationRevision != 2 || r.Operation.ThreadID != old.Operation.ThreadID {
		t.Fatalf("queued execution not resumed on original Thread: %+v submits=%d", r.Operation, repo.submitCalls)
	}
}

func advanceQueuedDispatchRecord(t *testing.T, f *threadToolFixture, store workspaceagent.ProjectDispatchRepository, record *workspaceagent.DispatchRecordForTest) {
	t.Helper()
	if err := f.app.AdvanceProjectDispatchForTest(t.Context(), f.principal, record); err != nil {
		t.Fatal(err)
	}
	updated, err := store.SaveDispatch(t.Context(), *record, record.Operation.Revision, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	*record = updated
}

func TestProjectDispatchQueueCancellationDoesNotStopEarlierTurn(t *testing.T) {
	f, store, q := newDispatchFixture(t)
	first, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	old := setQueuedDispatchPhase(t, store, first.ID, "accepted")
	q.OperationRevision, q.ExpectedRevision = 2, old.Operation.Revision
	second, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := store.GetDispatch(t.Context(), second.ID)
	r.Operation.CancelRequested = true
	calls := len(f.repo.requests)
	advanceQueuedDispatchRecord(t, f, store, &r)
	old, _ = store.GetDispatch(t.Context(), first.ID)
	if r.Operation.Phase != "cancelled" || old.Operation.Phase != "accepted" || old.Operation.CancelRequested {
		t.Fatalf("cancel queued operation touched predecessor: old=%+v next=%+v", old.Operation, r.Operation)
	}
	for _, request := range f.repo.requests[calls:] {
		if request.Operation != "project.get" {
			t.Fatalf("queued cancellation sent execution command: %+v", request)
		}
	}
}

func TestProjectDispatchClosedWorkStartsNewIdentityWithoutOverwritingHistory(t *testing.T) {
	f, store, repo, q := dispatchRecoveryFixture(t)
	first, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	old := setQueuedDispatchPhase(t, store, first.ID, "settled")
	f.repo.thread.Archived = true
	q.OperationRevision, q.ExpectedRevision = 2, old.Operation.Revision
	if _, err = f.app.DispatchProjectThread(t.Context(), f.principal, q); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("closed work reopened: %v", err)
	}
	q.WorkItemID, q.ExistingThreadID = "work-after-close", ""
	q.OperationRevision, q.ExpectedRevision = 1, 0
	q.Context = "继续旧工作：" + first.WorkItemID + " / " + first.ThreadID
	repo.missingThread = true
	next, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil || next.ThreadID == first.ThreadID || next.ExistingThreadID != "" || next.Phase != "pending_capacity" {
		t.Fatalf("new work identity not created: %+v %v", next, err)
	}
	preserved, _ := store.GetDispatch(t.Context(), first.ID)
	if preserved.Operation.Revision != old.Operation.Revision || preserved.Operation.ThreadID != first.ThreadID || !f.repo.thread.Archived {
		t.Fatalf("closed work history overwritten: %+v", preserved.Operation)
	}
}

func TestProjectDispatchArchiveAfterEnqueueRejectsExecutionAdmission(t *testing.T) {
	f, store, repo, q := dispatchRecoveryFixture(t)
	operation, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	f.repo.thread.Archived = true
	r, _ := store.GetDispatch(t.Context(), operation.ID)
	if err = f.app.AdvanceProjectDispatchForTest(t.Context(), f.principal, &r); !errors.Is(err, workspaceagent.ErrConflict) || repo.submitCalls != 0 || r.Submission != nil {
		t.Fatalf("archived work admitted after enqueue: %+v err=%v", r.Operation, err)
	}
}

func TestProjectWorkRecallIncludesQueuedRequirementsNotYetBoundToThread(t *testing.T) {
	f, store, q := newDispatchFixture(t)
	first, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	old := setQueuedDispatchPhase(t, store, first.ID, "accepted")
	f.repo.thread.WorkItemID, f.repo.thread.OperationRevision = q.WorkItemID, 1
	q.OperationRevision, q.ExpectedRevision = 2, old.Operation.Revision
	q.Objective = "追加取消场景验证"
	second, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	scope := workspaceagent.ProjectThreadScopeForTest(workspaceagent.TestProjectThreadScope{Project: f.repo.project, Conversation: workspaceagent.Conversation{ID: f.turn.ConversationID}})
	items, _, err := f.app.ProjectWorkDirectoryForTest(t.Context(), f.principal, f.turn, scope, workspaceagent.ProjectWorkRecallArguments{Query: "追加", Limit: 6}, "")
	if err != nil || len(items) != 1 {
		t.Fatalf("queued requirement missing from recall: %+v err=%v", items, err)
	}
	work := items[0]
	if work.WorkItemID != q.WorkItemID || work.OperationRevision != 2 || work.Revision != second.Revision || !work.Open || work.ThreadID != first.ThreadID {
		t.Fatalf("recall cannot safely append next operation: %+v", work)
	}
}

func TestProjectDispatchCannotReuseBusinessClosedThread(t *testing.T) {
	f, _, q := newDispatchFixture(t)
	f.repo.thread.Archived = true
	if _, err := f.app.DispatchProjectThread(t.Context(), f.principal, q); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("archived Thread reused: %v", err)
	}
	for _, thread := range []api.Thread{
		{State: api.ThreadActive},
		{State: api.ThreadActive, Archived: true},
		{State: api.ThreadCleaning},
		{State: api.ThreadCleaned},
		{State: api.ThreadFailed},
	} {
		work := workspaceagent.SummarizeProjectWork(thread)
		want := thread.State == api.ThreadActive && !thread.Archived
		if work.Open != want {
			t.Fatalf("wrong Open metadata: %+v", work)
		}
	}
}
