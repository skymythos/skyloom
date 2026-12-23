package tasksource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/interaction"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
	"testing"
	"time"
)

type taskBackend struct {
	execution                runnerport.Execution
	result                   runnerport.CommandResult
	input                    taskcontract.CompletionApprovalInput
	apply, lookup, reconcile int
	applyErr                 error
	readErr                  error
	pageCalls                []string
}

func (b *taskBackend) ListInteractionTasks(_ context.Context, cursor string, _ int) (taskcontract.InteractionTaskPage, error) {
	b.pageCalls = append(b.pageCalls, cursor)
	next := ""
	if cursor == "" {
		next = "second"
	}
	return taskcontract.InteractionTaskPage{Tasks: []taskcontract.InteractionTask{{TaskID: "task", WorkspaceID: "workspace", CreatedByUserID: "owner", Title: "Review"}}, NextCursor: next}, nil
}
func (b *taskBackend) GetInteractionTask(_ context.Context, workspace, id string) (taskcontract.InteractionTask, error) {
	if workspace != "workspace" || id != "task" {
		return taskcontract.InteractionTask{}, taskcontract.ErrTaskNotFound
	}
	return taskcontract.InteractionTask{WorkspaceID: workspace, TaskID: id, CreatedByUserID: "owner", Title: "Review"}, nil
}
func (b *taskBackend) GetApprovalExecution(context.Context, string, string) (runnerport.Execution, error) {
	return b.execution, b.readErr
}
func (b *taskBackend) DecideCompletionApprovalAuthorized(ctx context.Context, input taskcontract.CompletionApprovalInput, auth func(context.Context) error) (runnerport.Execution, error) {
	if err := auth(ctx); err != nil {
		return runnerport.Execution{}, err
	}
	b.apply++
	b.input = input
	return b.execution, b.applyErr
}
func (b *taskBackend) GetCompletionApprovalResult(_ context.Context, input taskcontract.CompletionApprovalInput) (runnerport.CommandResult, error) {
	b.lookup++
	b.input = input
	return b.result, nil
}
func (b *taskBackend) ReconcileCompletionApproval(context.Context, taskcontract.CompletionApprovalInput) (runnerport.CommandResult, error) {
	b.reconcile++
	return b.result, nil
}
func fixture(t *testing.T) (*Source, *taskBackend, *interaction.PostgresItemStore, *interaction.Service, *interaction.ItemService, interaction.Item, *bool) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	items, _ := interaction.NewPostgresItemStore(pool)
	if err = items.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	ops, _ := interaction.NewPostgresStore(pool)
	if err = ops.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	backend := &taskBackend{execution: runnerport.Execution{WorkspaceID: "workspace", TaskID: "task", ExecutionGeneration: 4, PendingApproval: &runnerport.PendingApproval{RequestVersionSupported: true, ID: "approval", WorkNodeID: "review", ExecutionGeneration: 4, RequestedAt: now, ExpiresAt: now.Add(time.Hour), Artifact: runnerport.Artifact{Digest: "digest", Name: "report", Path: "report.md"}}}}
	revoked := false
	auth := func(_ context.Context, s interaction.Scope) error {
		if revoked || s.WorkspaceID != "workspace" || s.ActorUserID != "actor" {
			return interaction.ErrForbidden
		}
		return nil
	}
	source, _ := New(backend, items, auth)
	service, _ := interaction.NewService(ops, map[string]interaction.Source{Kind: source}, auth)
	query, _ := interaction.NewItemService(items, service, map[string]interaction.ItemSource{Kind: source}, auth)
	if _, err = source.ScanPage(t.Context(), "", 10); err != nil {
		t.Fatal(err)
	}
	list, _, err := items.ListStoredItems(t.Context(), "workspace", interaction.ListOptions{Limit: 10})
	if err != nil || len(list) != 1 {
		t.Fatalf("items=%+v err=%v", list, err)
	}
	return source, backend, items, service, query, list[0], &revoked
}
func intent(item interaction.Item) interaction.Intent {
	return interaction.Intent{Scope: interaction.Scope{WorkspaceID: "workspace", ActorUserID: "actor"}, IdempotencyKey: "intent", ItemID: item.ItemID, RequestVersion: item.RequestVersion, ActionID: "request_changes", Inputs: map[string]string{"reason": "fix"}}
}
func operation(t *testing.T, s *Source, item interaction.Item) interaction.Operation {
	t.Helper()
	i := intent(item)
	p, err := s.Prepare(t.Context(), i)
	if err != nil {
		t.Fatal(err)
	}
	return interaction.Operation{Intent: i, PreparedAction: p, SourceCommandKey: "source-key", SourceKind: Kind}
}
func TestSourcePreservesActualTimeoutAndUsesPureCommandLookup(t *testing.T) {
	source, backend, _, _, _, item, _ := fixture(t)
	op := operation(t, source, item)
	result := runnerport.Execution{WorkspaceID: "workspace", TaskID: "task", ExecutionGeneration: 4, ApprovalJournal: []runnerport.ApprovalRecord{{CommandID: "different", ApprovalID: "approval", Decision: runnerport.ApprovalApprove}, {CommandID: "source-key", ApprovalID: "approval", Decision: runnerport.ApprovalTimeout, DecidedAt: time.Now().UTC()}}}
	backend.result = runnerport.CommandResult{Status: runnerport.CommandResultCompleted, Execution: &result}
	found, err := source.Lookup(t.Context(), op)
	if err != nil || found.State != interaction.OutcomeConfirmed || backend.apply != 0 || backend.reconcile != 0 {
		t.Fatalf("lookup side effects/result: %+v %v", found, err)
	}
	var outcome map[string]any
	_ = json.Unmarshal(found.Resolution.Outcome, &outcome)
	if outcome["decision"] != "timeout" {
		t.Fatalf("invented user decision: %s", found.Resolution.Outcome)
	}
	if backend.input.IdempotencyKey != "source-key" || backend.input.RequestedByUserID != "actor" || backend.input.ExpectedArtifactDigest != "digest" || !backend.input.ExpectedRequestedAt.Equal(item.RequestedAt) {
		t.Fatalf("incorrect actual command contract %+v", backend.input)
	}
	if err = source.ReconcileResult(t.Context(), op, found.Resolution); err != nil || backend.reconcile != 1 || backend.apply != 0 {
		t.Fatalf("repair failed or replayed %v", err)
	}
	result.ApprovalJournal = result.ApprovalJournal[:1]
	found, err = source.Lookup(t.Context(), op)
	if err != nil || found.State != interaction.OutcomeUnknown {
		t.Fatalf("other command was treated as ours: %+v %v", found, err)
	}
	for _, status := range []runnerport.CommandResultStatus{runnerport.CommandResultNotFound, runnerport.CommandResultOutcomeUnknown, runnerport.CommandResultInProgress} {
		backend.result = runnerport.CommandResult{Status: status}
		found, err = source.Lookup(t.Context(), op)
		if err != nil || found.ReplaySafe || backend.apply != 0 {
			t.Fatalf("unsafe replay %+v %v", found, err)
		}
	}
}
func TestSourceValidationRevocationIncarnationAndIdempotentResolvedRetry(t *testing.T) {
	source, backend, store, service, query, item, revoked := fixture(t)
	i := intent(item)
	wrong := i
	wrong.RequestVersion = "old"
	if _, err := source.Prepare(t.Context(), wrong); !errors.Is(err, interaction.ErrVersionConflict) {
		t.Fatalf("version accepted: %v", err)
	}
	wrong = i
	wrong.Inputs = map[string]string{"ignored": "secret"}
	if _, err := source.Prepare(t.Context(), wrong); !errors.Is(err, interaction.ErrInvalid) {
		t.Fatalf("unknown input accepted: %v", err)
	}
	receipt, err := query.SubmitItem(t.Context(), i)
	if err != nil {
		t.Fatal(err)
	}
	*revoked = true
	if _, err = service.ProcessOne(t.Context()); err != nil || backend.apply != 0 {
		t.Fatalf("revoked intent dispatched: %v", err)
	}
	*revoked = false
	stored, err := service.Get(t.Context(), i.Scope, receipt.OperationID)
	if err != nil || stored.State != interaction.Rejected {
		t.Fatalf("revoked result %+v %v", stored, err)
	}
	item.State = "resolved"
	item.ObservedAt = time.Now().UTC()
	if err = store.UpsertItem(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	backend.readErr = errors.New("source offline")
	retry, err := query.SubmitItem(t.Context(), i)
	if err != nil || retry.OperationID != receipt.OperationID {
		t.Fatalf("resolved idempotent retry lost: %+v %v", retry, err)
	}
	backend.readErr = nil
	oldID := item.ItemID
	backend.execution.PendingApproval.RequestedAt = backend.execution.PendingApproval.RequestedAt.Add(time.Second)
	if _, err = source.ScanPage(t.Context(), "second", 10); err != nil {
		t.Fatal(err)
	}
	current, _, err := store.ListStoredItems(t.Context(), "workspace", interaction.ListOptions{Limit: 10})
	if err != nil || len(current) != 1 || current[0].ItemID == oldID {
		t.Fatalf("reused request merged: %+v %v", current, err)
	}
}
func TestSourceMissingJournalDoesNotReportSuccessAndScanReportsFailure(t *testing.T) {
	source, backend, _, _, _, item, revoked := fixture(t)
	op := operation(t, source, item)
	if _, err := source.Apply(t.Context(), op); err == nil {
		t.Fatal("snapshot without actual journal was accepted")
	}
	*revoked = true
	before := backend.apply
	result, err := source.Apply(t.Context(), op)
	if err != nil || result.State != interaction.Rejected || backend.apply != before {
		t.Fatalf("commit authorization bypassed %+v %v", result, err)
	}
	backend.readErr = fmt.Errorf("runner unavailable")
	next, err := source.ScanPage(t.Context(), "", 10)
	if err == nil || next != "second" {
		t.Fatalf("failure swallowed or scan stuck next=%s err=%v", next, err)
	}
}

func TestSourcePublicOutcomeRequiresExactRequestIncarnation(t *testing.T) {
	source, backend, _, _, _, item, _ := fixture(t)
	sameIDLater := runnerport.ApprovalRecord{CommandID: "other-command", ApprovalID: item.SourceRef.RequestID, Decision: runnerport.ApprovalApprove, RequestedAt: item.RequestedAt.Add(time.Second), ExecutionGeneration: item.SourceRef.ExecutionGeneration, ArtifactDigest: item.SourceRef.ArtifactDigest, WorkNodeID: item.SourceRef.WorkNodeID, DecidedAt: time.Now().Add(2 * time.Second)}
	backend.execution.PendingApproval = nil
	backend.execution.ApprovalJournal = []runnerport.ApprovalRecord{sameIDLater}
	old, err := source.RefreshItem(t.Context(), item)
	if err != nil || old.State != "resolved" || len(old.DomainOutcome) > 0 {
		t.Fatalf("later request result leaked to old incarnation: %+v %v", old, err)
	}
	sameIDLater.RequestedAt = item.RequestedAt
	backend.execution.ApprovalJournal = []runnerport.ApprovalRecord{sameIDLater}
	correct, err := source.RefreshItem(t.Context(), item)
	if err != nil || len(correct.DomainOutcome) == 0 {
		t.Fatalf("real incarnation result missing: %+v %v", correct, err)
	}
}
func TestLegacyRunnerCannotEnableUnprotectedApproval(t *testing.T) {
	source, backend, _, _, query, item, _ := fixture(t)
	backend.execution.PendingApproval.RequestVersionSupported = false
	if _, err := source.ScanPage(t.Context(), "", 10); err == nil {
		t.Fatal("legacy projection without precise request version enabled")
	}
	got, err := query.GetItem(t.Context(), interaction.Scope{WorkspaceID: "workspace", ActorUserID: "actor"}, item.ItemID)
	if err != nil || got.State != "pending" || got.Freshness != "stale" || len(got.Actions) != 0 {
		t.Fatalf("unsupported source incorrectly closed request %+v %v", got, err)
	}
}

func TestViewRevisionChangesWithoutChangingRequestVersion(t *testing.T) {
	pending := runnerport.PendingApproval{RequestVersionSupported: true, ID: "request", WorkNodeID: "review", ExecutionGeneration: 4, RequestedAt: time.Now().UTC(), Artifact: runnerport.Artifact{Digest: "digest"}}
	task := taskcontract.InteractionTask{TaskID: "task", WorkspaceID: "workspace", Title: "Original title"}
	before := project(task, pending)
	task.Title = "Updated title"
	after := project(task, pending)
	if before.ItemID != after.ItemID || before.RequestVersion != after.RequestVersion || before.ViewRevision == after.ViewRevision {
		t.Fatalf("presentation changed intent identity: before=%+v after=%+v", before, after)
	}
}

func TestReceivedTypedApprovalRejectionFinishesReceiptButMissingEvidenceDoesNot(t *testing.T) {
	source, backend, _, operations, query, item, _ := fixture(t)
	receipt, err := query.SubmitItem(t.Context(), intent(item))
	if err != nil {
		t.Fatal(err)
	}
	backend.applyErr = taskcontract.ErrStageNotResumable
	if _, err = operations.ProcessOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	result, err := operations.Get(t.Context(), intent(item).Scope, receipt.OperationID)
	if err != nil || result.State != interaction.Rejected || result.FailureCode != "request_changed" || backend.apply != 1 {
		t.Fatalf("definitive rejection stuck in reconcile %+v %v", result, err)
	}
	op := operation(t, source, item)
	backend.result = runnerport.CommandResult{Status: runnerport.CommandResultNotFound}
	missing, err := source.Lookup(t.Context(), op)
	if err != nil || missing.State != interaction.OutcomeNotFound || missing.ReplaySafe {
		t.Fatalf("absence falsely proved rejection %+v %v", missing, err)
	}
	backend.result = runnerport.CommandResult{Status: runnerport.CommandResultCompleted, Execution: &backend.execution}
	unknown, err := source.Lookup(t.Context(), op)
	if err != nil || unknown.State != interaction.OutcomeUnknown {
		t.Fatalf("journal-less snapshot falsely proved rejection %+v %v", unknown, err)
	}
}

func TestExpiredPendingApprovalProjectsInvalidatedAndLeavesList(t *testing.T) {
	source, backend, store, _, query, item, _ := fixture(t)
	task, err := backend.GetInteractionTask(t.Context(), item.WorkspaceID, item.SourceRef.ResourceID)
	if err != nil {
		t.Fatal(err)
	}
	backend.execution.PendingApproval.RequestedAt = time.Now().UTC().Add(-time.Hour)
	backend.execution.PendingApproval.ExpiresAt = backend.execution.PendingApproval.RequestedAt.Add(time.Minute)
	expiredID := project(task, *backend.execution.PendingApproval).ItemID
	if _, err := source.ScanPage(t.Context(), "", 10); err != nil {
		t.Fatal(err)
	}
	previous, err := store.GetStoredItem(t.Context(), "workspace", item.ItemID)
	if err != nil || previous.State != "resolved" || len(previous.Actions) != 0 {
		t.Fatalf("previous approval was not closed: %+v %v", previous, err)
	}
	stored, err := store.GetStoredItem(t.Context(), "workspace", expiredID)
	if err != nil || stored.State != "invalidated" || len(stored.Actions) != 0 {
		t.Fatalf("expired approval remained pending: %+v %v", stored, err)
	}
	page, err := query.List(t.Context(), interaction.Scope{WorkspaceID: "workspace", ActorUserID: "actor"}, interaction.ListOptions{Limit: 10})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("expired approval remained in List: %+v %v", page, err)
	}
}
