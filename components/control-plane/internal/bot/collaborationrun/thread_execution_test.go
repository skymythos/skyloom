package collaborationrun

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func threadExecutionFixture(t *testing.T, bounded bool) (*harness, Root, ThreadExecution) {
	t.Helper()
	h := newHarness(t)
	if !bounded {
		var err error
		h.svc, err = New(Config{Repository: h.repo, Authority: h.auth, Targets: h.targets, Checker: h.checker, BudgetMode: BudgetNone, ProofMaxAge: time.Minute, LeaseTTL: testLease, Owner: "thread-execution-test"})
		if err != nil {
			t.Fatal(err)
		}
	}
	root := h.openFusion("thread-main", "human-source")
	target := ExecutionTarget{Kind: TargetDevelopmentEnvironment, ID: "original-env", Generation: 7}
	if err := h.repo.BindNativeCoordinator(h.ctx, CoordinatorActivation{ID: "native", RootID: root.ID, SessionID: root.ConversationID, InvocationID: "native", NativeTurnID: root.SourceTurnID, Target: target}); err != nil {
		t.Fatal(err)
	}
	in := ThreadExecution{ID: "child-execution", RootID: root.ID, OwnerUserID: root.OwnerUserID, WorkspaceID: root.WorkspaceID, ParentConversationID: root.ConversationID, SourceTurnID: root.SourceTurnID, ConversationID: "thread-child", TurnID: "child-turn", StartKey: "stable-start", RequestDigest: inputSHA("thread"), Target: target}
	return h, root, in
}

func TestThreadExecutionOwnsSlotAcrossReplayUnknownAndMigration(t *testing.T) {
	h, root, in := threadExecutionFixture(t, false)
	value, err := h.repo.RegisterThreadExecution(h.ctx, in)
	if err != nil || value.State != ThreadDispatchIntent || value.Revision != 1 {
		t.Fatalf("register=%+v %v", value, err)
	}
	replay, err := h.repo.RegisterThreadExecution(h.ctx, in)
	if err != nil || replay.Revision != value.Revision {
		t.Fatalf("replay=%+v %v", replay, err)
	}
	got := h.root(root.ID)
	if got.ActiveCount != 1 || got.AdmittedCount != 0 || got.ReservedTokens != 0 {
		t.Fatalf("fake delegation or missing slot: %+v", got)
	}
	if err = h.repo.Migrate(h.ctx); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewPostgresRepository(h.pool)
	if err != nil {
		t.Fatal(err)
	}
	unknown, err := reopened.MarkThreadExecution(h.ctx, value.ID, value.Revision, ThreadUnknown)
	if err != nil || unknown.State != ThreadUnknown {
		t.Fatal(unknown, err)
	}
	if _, err = reopened.MarkThreadExecution(h.ctx, value.ID, value.Revision, ThreadAccepted); !errors.Is(err, ErrConflict) {
		t.Fatal("stale CAS", err)
	}
	accepted, err := reopened.MarkThreadExecution(h.ctx, value.ID, unknown.Revision, ThreadAccepted)
	if err != nil || accepted.State != ThreadAccepted {
		t.Fatal(accepted, err)
	}
	if _, err = reopened.MarkThreadExecution(h.ctx, value.ID, accepted.Revision, ThreadAccepted); err != nil {
		t.Fatal(err)
	}
	changed := in
	changed.TurnID = "another-turn"
	if _, err = reopened.RegisterThreadExecution(h.ctx, changed); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatal("changed replay", err)
	}
	if h.count(`SELECT thread_execution_count FROM collaboration_roots WHERE id=$1`, root.ID) != 1 {
		t.Fatal("duplicate admission")
	}
}

func TestThreadExecutionStopWaitsForEvidenceAndSettlesRawUsageOnce(t *testing.T) {
	h, root, in := threadExecutionFixture(t, false)
	value, err := h.repo.RegisterThreadExecution(h.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.repo.MarkThreadExecution(h.ctx, value.ID, value.Revision, ThreadUnknown); err != nil {
		t.Fatal(err)
	}
	if err = h.repo.CompleteCoordinator(h.ctx, "native"); err != nil {
		t.Fatal(err)
	}
	stopped, _, err := h.repo.RequestStop(h.ctx, root.ID, StopCancel, "owner stop")
	if err != nil || stopped.State != RootCancelling || stopped.ActiveCount != 1 {
		t.Fatalf("premature exit=%+v %v", stopped, err)
	}
	pending, err := h.repo.PendingThreadExecutions(h.ctx, "")
	if err != nil || len(pending) != 1 || pending[0].State != ThreadCancelRequested {
		t.Fatal(pending, err)
	}
	current := pending[0]
	if _, err = h.repo.MarkThreadExecution(h.ctx, current.ID, value.Revision, ThreadAccepted); err != nil {
		t.Fatal("late accept must preserve cancellation", err)
	}
	if err = h.repo.CompleteThreadExecution(h.ctx, current.ID, value.Revision, "canceled", json.RawMessage(`[]`)); !errors.Is(err, ErrConflict) {
		t.Fatal("stale exit", err)
	}
	usage := json.RawMessage(`[{"inputTokens":123,"reportedCostUsd":0.04}]`)
	if err = h.repo.CompleteThreadExecution(h.ctx, current.ID, current.Revision, "canceled", usage); err != nil {
		t.Fatal(err)
	}
	if err = h.repo.CompleteThreadExecution(h.ctx, current.ID, current.Revision, "canceled", usage); err != nil {
		t.Fatal("duplicate evidence", err)
	}
	if err = h.repo.CompleteThreadExecution(h.ctx, current.ID, current.Revision, "canceled", json.RawMessage(`[]`)); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatal("changed usage", err)
	}
	if err = h.repo.CompleteThreadExecution(h.ctx, current.ID, current.Revision, "succeeded", usage); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatal("changed status", err)
	}
	got := h.root(root.ID)
	if got.State != RootCancelled || got.ActiveCount != 0 || got.SettledTokens != 0 || got.SettledCostMicros != 0 {
		t.Fatalf("unbudgeted ledger changed or exit lost: %+v", got)
	}
	done, err := h.repo.ThreadExecution(h.ctx, current.ID)
	if err != nil || !json.Valid(done.RawUsage) || done.TerminalStatus != "canceled" {
		t.Fatal(done, err)
	}
}

func TestThreadExecutionLastSharedSlotRace(t *testing.T) {
	h, root, in := threadExecutionFixture(t, false)
	if _, err := h.pool.Exec(h.ctx, `UPDATE collaboration_roots SET max_concurrency=1 WHERE id=$1`, root.ID); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 12)
	for i := range 12 {
		wg.Go(func() {
			next := in
			next.ID, next.TurnID, next.StartKey = fmt.Sprintf("execution-%d", i), fmt.Sprintf("turn-%d", i), fmt.Sprintf("start-%d", i)
			_, err := h.repo.RegisterThreadExecution(h.ctx, next)
			results <- err
		})
	}
	wg.Wait()
	close(results)
	winners := 0
	for err := range results {
		if err == nil {
			winners++
			continue
		}
		if !errors.Is(err, ErrConcurrencyLimit) {
			t.Fatal(err)
		}
	}
	if winners != 1 || h.root(root.ID).ActiveCount != 1 || h.count(`SELECT count(*) FROM collaboration_thread_executions`) != 1 {
		t.Fatalf("winners=%d", winners)
	}
}

func TestThreadExecutionAdmissionFencesRootSourceTargetAndHardBudget(t *testing.T) {
	for _, scenario := range []string{"hard", "paused", "stopped", "blocked", "source", "target", "owner", "workspace", "parent", "invalid"} {
		t.Run(scenario, func(t *testing.T) {
			h, root, in := threadExecutionFixture(t, scenario == "hard")
			want := ErrForbidden
			switch scenario {
			case "hard":
				want = ErrEnforcementUnavailable
			case "paused":
				_, _ = h.repo.SetPaused(h.ctx, root.ID, root.OwnerUserID, root.Revision, true)
				want = ErrRootNotActive
			case "stopped":
				_, _, _ = h.repo.RequestStop(h.ctx, root.ID, StopCancel, "stop")
				want = ErrRootNotActive
			case "blocked":
				_, _ = h.pool.Exec(h.ctx, `UPDATE collaboration_roots SET admission_blocked=true WHERE id=$1`, root.ID)
				want = ErrAdmissionBlocked
			case "source":
				in.SourceTurnID = "another-root-source"
				want = ErrNotCoordinator
			case "target":
				in.Target.Generation++
				want = ErrTargetMismatch
			case "owner":
				in.OwnerUserID = "foreign-owner"
			case "workspace":
				in.WorkspaceID = "foreign-workspace"
			case "parent":
				in.ParentConversationID = "another-main"
			case "invalid":
				in.StartKey = ""
				want = ErrInvalid
			}
			if _, err := h.repo.RegisterThreadExecution(h.ctx, in); !errors.Is(err, want) {
				t.Fatalf("want=%v got=%v", want, err)
			}
			if h.root(root.ID).ActiveCount != 0 || h.count(`SELECT count(*) FROM collaboration_thread_executions`) != 0 {
				t.Fatal("refused admission changed slots")
			}
		})
	}
}

func TestThreadExecutionWorkBindingAcceptedAtAndDiagnostics(t *testing.T) {
	h, root, in := threadExecutionFixture(t, false)
	in.WorkItemID = "work-1"
	in.ExecutionGeneration = 2
	in.RequirementsRevision = 3
	value, err := h.repo.RegisterThreadExecution(h.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if value.WorkItemID != "work-1" || value.ExecutionGeneration != 2 || value.RequirementsRevision != 3 || value.Accepted() {
		t.Fatalf("unexpected registered work binding: %+v", value)
	}
	mismatch := in
	mismatch.ExecutionGeneration = 3
	if _, err = h.repo.RegisterThreadExecution(h.ctx, mismatch); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("mismatched generation error = %v, want ErrIdempotencyConflict", err)
	}
	invalid := in
	invalid.ID, invalid.StartKey, invalid.TurnID = "invalid-binding", "invalid-start", "invalid-turn"
	invalid.RequirementsRevision = 0
	if _, err = h.repo.RegisterThreadExecution(h.ctx, invalid); !errors.Is(err, ErrInvalid) {
		t.Fatalf("partial work binding error = %v, want ErrInvalid", err)
	}
	accepted, err := h.repo.MarkThreadExecution(h.ctx, value.ID, value.Revision, ThreadAccepted)
	if err != nil || !accepted.Accepted() || accepted.AcceptedAt == nil {
		t.Fatalf("MarkThreadExecution(accepted) = %+v, %v", accepted, err)
	}
	if _, _, err = h.repo.RequestStop(h.ctx, root.ID, StopCancel, "owner stop"); err != nil {
		t.Fatal(err)
	}
	cancelling, err := h.repo.ThreadExecution(h.ctx, value.ID)
	if err != nil || cancelling.State != ThreadCancelRequested || !cancelling.Accepted() {
		t.Fatalf("Accepted() lost after stop: %+v, %v", cancelling, err)
	}
	if err = h.repo.RecordThreadExecutionDiagnostic(h.ctx, value.ID, "wait_stopped", "stage_timeout", 2*time.Second); err != nil {
		t.Fatal(err)
	}
	diagnosed, err := h.repo.ThreadExecution(h.ctx, value.ID)
	if err != nil {
		t.Fatal(err)
	}
	if diagnosed.Revision != cancelling.Revision || diagnosed.LastStage != "wait_stopped" || diagnosed.LastError != "stage_timeout" || diagnosed.FailureCount != 1 || diagnosed.NextObserveAt == nil {
		t.Fatalf("diagnostic corrupted revision or fields: before=%+v after=%+v", cancelling, diagnosed)
	}
	if err = h.repo.CompleteThreadExecution(h.ctx, diagnosed.ID, diagnosed.Revision, "canceled", json.RawMessage(`[]`)); err != nil {
		t.Fatal(err)
	}
	terminal, err := h.repo.ThreadExecution(h.ctx, value.ID)
	if err != nil || terminal.LastStage != "" || terminal.LastError != "" || terminal.FailureCount != 0 || terminal.NextObserveAt != nil {
		t.Fatalf("terminal did not clear diagnostics: %+v, %v", terminal, err)
	}
}

func TestThreadExecutionBackfillWorkBindingIsIdempotentAndConflictSafe(t *testing.T) {
	h, _, in := threadExecutionFixture(t, false)
	value, err := h.repo.RegisterThreadExecution(h.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.repo.RecordThreadExecutionWorkBinding(h.ctx, value.ID, "work-legacy", 1, 2); err != nil {
		t.Fatal(err)
	}
	after, err := h.repo.ThreadExecution(h.ctx, value.ID)
	if err != nil || after.Revision != value.Revision || after.WorkItemID != "work-legacy" || after.ExecutionGeneration != 1 || after.RequirementsRevision != 2 {
		t.Fatalf("backfill unexpected: before=%+v after=%+v err=%v", value, after, err)
	}
	if err = h.repo.RecordThreadExecutionWorkBinding(h.ctx, value.ID, "work-legacy", 1, 2); err != nil {
		t.Fatal("idempotent backfill failed", err)
	}
	if err = h.repo.RecordThreadExecutionWorkBinding(h.ctx, value.ID, "work-other", 1, 2); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("conflicting backfill error = %v, want ErrIdempotencyConflict", err)
	}
}

func TestThreadExecutionMigrationPreservesPopulated018RootsAndDelegations(t *testing.T) {
	h, root, in := threadExecutionFixture(t, false)
	legacy := h.openRoot("legacy-main", "legacy-source")
	delegation := h.admit(legacy, "legacy-delegation", "sess-a").Delegation
	// 仅在隔离测试库还原 018 的空扩展表及旧约束，保留已有业务数据。
	_, err := h.pool.Exec(h.ctx, `DROP TABLE collaboration_thread_executions; ALTER TABLE collaboration_roots DROP CONSTRAINT collaboration_roots_execution_slots; ALTER TABLE collaboration_roots DROP COLUMN thread_execution_count; ALTER TABLE collaboration_roots ADD CONSTRAINT legacy_execution_slots CHECK(active_count <= admitted_count)`)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.repo.Migrate(h.ctx); err != nil {
		t.Fatal(err)
	}
	if got := h.root(legacy.ID); got.ActiveCount != 1 || got.AdmittedCount != 1 {
		t.Fatal("migration rewrote existing counters", got)
	}
	if got := h.delegation(delegation.ID); got.State != delegation.State || got.TargetSessionID != delegation.TargetSessionID {
		t.Fatal("migration rewrote existing delegation", got)
	}
	if _, err = h.repo.RegisterThreadExecution(h.ctx, in); err != nil {
		t.Fatal(err)
	}
	if err = h.repo.Migrate(h.ctx); err != nil {
		t.Fatal(err)
	}
	if got := h.root(root.ID); got.ActiveCount != 1 || got.AdmittedCount != 0 {
		t.Fatal("new execution became a fake delegation", got)
	}
	if h.count(`SELECT thread_execution_count FROM collaboration_roots WHERE id=$1`, legacy.ID) != 0 || h.count(`SELECT count(*) FROM collaboration_thread_executions`) != 1 {
		t.Fatal("migration replay lost execution or changed legacy history")
	}
}

func TestThreadExecutionRejectsUnknownTransitionAndInvalidExit(t *testing.T) {
	h, _, in := threadExecutionFixture(t, false)
	if _, err := h.repo.RegisterThreadExecution(h.ctx, in); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.MarkThreadExecution(h.ctx, in.ID, 1, ThreadTerminal); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := h.repo.MarkThreadExecution(h.ctx, "missing", 1, ThreadAccepted); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	for _, status := range []string{"input_required", "running", ""} {
		if err := h.repo.CompleteThreadExecution(h.ctx, in.ID, 1, status, json.RawMessage(`[]`)); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
	if err := h.repo.CompleteThreadExecution(h.ctx, in.ID, 1, "succeeded", json.RawMessage(`{`)); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}
