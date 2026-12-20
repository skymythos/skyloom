package agentconversation

import (
	"context"
	"errors"
	"fmt"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func cleanupRequest(thread api.Thread, key string, discard bool) api.Request {
	return api.Request{Operation: "project.thread.cleanup", WorkspaceID: thread.WorkspaceID, ProjectID: thread.ProjectID, ConversationID: thread.ID, IdempotencyKey: key, Value: encode(api.ThreadCleanup{ExpectedRevision: thread.Revision, DiscardChanges: discard})}
}

func TestThreadCleanupFencesExecutionAndPreservesHistory(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, workspace := threadFixture(t, store)
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "clean"))
	accept := threadAcceptance(t, store, thread, "queued")
	a, _, err := store.Accept(t.Context(), accept, "queued")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.ThreadOperation(t.Context(), cleanupRequest(thread, "busy", false)); !errors.Is(err, ErrActive) {
		t.Fatalf("queued cleaned: %v", err)
	}
	if workspace.cleanups != 0 {
		t.Fatal("filesystem touched for queued thread")
	}
	if err = store.Start(t.Context(), thread.WorkspaceID, thread.ID, a.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ThreadOperation(t.Context(), cleanupRequest(thread, "running", false)); !errors.Is(err, ErrActive) {
		t.Fatalf("running cleaned: %v", err)
	}
	if err = store.AppendNative(t.Context(), thread.WorkspaceID, thread.ID, a.Turn.ID, native.Event{Sequence: 1, Kind: "completed", Text: "实际产物"}); err != nil {
		t.Fatal(err)
	}
	late := threadAcceptance(t, store, thread, "late")
	workspace.cleanup = func(ctx context.Context, current api.Thread, discard bool) (api.Thread, error) {
		stored, readErr := store.Thread(ctx, thread.WorkspaceID, thread.ID)
		if readErr != nil || stored.State != api.ThreadCleaning {
			t.Fatalf("not fenced: %+v %v", stored, readErr)
		}
		if _, _, writeErr := store.Accept(ctx, late, "late"); !errors.Is(writeErr, ErrConflict) {
			t.Fatalf("late accept=%v", writeErr)
		}
		if _, writeErr := store.Prepare(ctx, accept.Conversation); !errors.Is(writeErr, ErrConflict) {
			t.Fatalf("late prepare=%v", writeErr)
		}
		return current, nil
	}
	value, err := store.ThreadOperation(t.Context(), cleanupRequest(thread, "cleanup", false))
	if err != nil {
		t.Fatal(err)
	}
	cleaned := value.(api.Thread)
	if cleaned.State != api.ThreadCleaned || cleaned.ReviewStatus != api.ThreadReviewPending || workspace.cleanups != 1 {
		t.Fatalf("cleaned=%+v", cleaned)
	}
	replay, fresh, err := store.Accept(t.Context(), accept, "queued")
	if err != nil || fresh || replay.Turn.ID != a.Turn.ID {
		t.Fatalf("cleaned replay=%+v fresh=%t err=%v", replay, fresh, err)
	}
	if err = store.Start(t.Context(), thread.WorkspaceID, thread.ID, a.Turn.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("cleaned start=%v", err)
	}
	if _, err = store.ThreadOperation(t.Context(), cleanupRequest(cleaned, "again", false)); err != nil || workspace.cleanups != 1 {
		t.Fatalf("cleanup replay=%v count=%d", err, workspace.cleanups)
	}
	detail, err := store.Detail(t.Context(), thread.WorkspaceID, thread.ID)
	if err != nil || len(detail.Messages) != 2 || detail.Messages[1].Text != "实际产物" {
		t.Fatalf("history lost=%+v %v", detail, err)
	}
}

func TestThreadPreparationFailureAndRestartRecovery(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, workspace := threadFixture(t, store)
	workspace.prepare = func(ctx context.Context, current api.Thread) (api.Thread, error) {
		stored, err := store.Thread(ctx, current.WorkspaceID, current.ID)
		if err != nil || stored.State != api.ThreadPreparing {
			t.Fatalf("preparing not persisted=%+v %v", stored, err)
		}
		current.RootPath = "/retained-plan"
		return current, fmt.Errorf("prepare interrupted")
	}
	q := threadCreateRequest(project, parent, "restart")
	if _, err := store.ThreadOperation(t.Context(), q); err == nil {
		t.Fatal("prepare failure hidden")
	}
	failed, err := store.Thread(t.Context(), project.WorkspaceID, q.ConversationID)
	if err != nil || failed.State != api.ThreadFailed || failed.RootPath != "/retained-plan" {
		t.Fatalf("failed=%+v %v", failed, err)
	}
	if _, _, err = store.Accept(t.Context(), threadAcceptance(t, store, failed, "invalid"), "invalid"); !errors.Is(err, ErrConflict) {
		t.Fatalf("failed writable=%v", err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(store.root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	reopened.SetThreadWorkspace(&threadWorkspaceStub{})
	thread := createThreadFixture(t, reopened, q)
	if thread.State != api.ThreadActive || thread.ID != failed.ID || thread.Name != failed.Name || thread.Context.Project.Revision != failed.Context.Project.Revision {
		t.Fatalf("recovery=%+v", thread)
	}
	if _, err = reopened.ThreadOperation(t.Context(), api.Request{Operation: "project.thread.get", WorkspaceID: thread.WorkspaceID, ProjectID: thread.ProjectID, ConversationID: thread.ID}); err != nil {
		t.Fatal(err)
	}
}

func TestThreadCleanupDirtyRefusalAndPartialFailureRecovery(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, workspace := threadFixture(t, store)
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "dirty", "repo"))
	workspace.cleanup = func(_ context.Context, current api.Thread, _ bool) (api.Thread, error) { return current, ErrConflict }
	dirtyRequest := cleanupRequest(thread, "dirty", false)
	if _, err := store.ThreadOperation(t.Context(), dirtyRequest); !errors.Is(err, ErrConflict) {
		t.Fatalf("dirty=%v", err)
	}
	changedRequest := dirtyRequest
	changedRequest.Value = encode(api.ThreadCleanup{ExpectedRevision: thread.Revision, DiscardChanges: true})
	if _, err := store.ThreadOperation(t.Context(), changedRequest); !errors.Is(err, ErrConflict) {
		t.Fatalf("dirty key changed payload=%v", err)
	}
	staleForce := changedRequest
	staleForce.IdempotencyKey = "stale-force"
	if _, err := store.ThreadOperation(t.Context(), staleForce); !errors.Is(err, ErrConflict) {
		t.Fatalf("force ignored current revision=%v", err)
	}
	thread, _ = store.Thread(t.Context(), thread.WorkspaceID, thread.ID)
	if thread.State != api.ThreadActive {
		t.Fatalf("dirty refusal made read-only: %+v", thread)
	}
	workspace.cleanup = func(_ context.Context, current api.Thread, _ bool) (api.Thread, error) {
		return current, fmt.Errorf("partial cleanup")
	}
	q := cleanupRequest(thread, "partial", true)
	if _, err := store.ThreadOperation(t.Context(), q); err == nil {
		t.Fatal("partial failure hidden")
	}
	thread, _ = store.Thread(t.Context(), thread.WorkspaceID, thread.ID)
	if thread.State != api.ThreadCleaning {
		t.Fatalf("partial not fenced: %+v", thread)
	}
	workspace.cleanup = nil
	value, err := store.ThreadOperation(t.Context(), q)
	if err != nil || value.(api.Thread).State != api.ThreadCleaned {
		t.Fatalf("cleanup recovery=%+v %v", value, err)
	}
}

func TestThreadReviewDoesNotFollowRuntimeCompletion(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "review"))
	// 空 Thread 没有交付证据，不能因状态 active 就接受。
	empty := api.Request{Operation: "project.thread.review", WorkspaceID: thread.WorkspaceID, ProjectID: thread.ProjectID, ConversationID: thread.ID, IdempotencyKey: "empty-review", Value: encode(api.ThreadReview{ExpectedRevision: thread.Revision, Status: api.ThreadReviewAccepted})}
	if _, err := store.ThreadOperation(t.Context(), empty); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty review=%v", err)
	}
	initial, _, err := store.Accept(t.Context(), threadAcceptance(t, store, thread, "initial"), "initial")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Start(t.Context(), thread.WorkspaceID, thread.ID, initial.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = store.AppendNative(t.Context(), thread.WorkspaceID, thread.ID, initial.Turn.ID, native.Event{Sequence: 1, Kind: "completed", Text: "交付"}); err != nil {
		t.Fatal(err)
	}
	thread, _ = store.Thread(t.Context(), thread.WorkspaceID, thread.ID)
	delivery := thread.Overview.LatestDelivery
	q := api.Request{Operation: "project.thread.review", WorkspaceID: thread.WorkspaceID, ProjectID: thread.ProjectID, ConversationID: thread.ID, IdempotencyKey: "review", Value: encode(api.ThreadReview{ExpectedRevision: thread.Revision, Status: api.ThreadReviewAccepted, Note: "独立检查通过", DeliveryID: delivery.ID, DeliveryDigest: delivery.Digest, RequirementsRevision: delivery.RequirementsRevision, ExecutionGeneration: delivery.ExecutionGeneration})}
	value, err := store.ThreadOperation(t.Context(), q)
	if err != nil || value.(api.Thread).ReviewStatus != api.ThreadReviewAccepted {
		t.Fatalf("review=%+v %v", value, err)
	}
	if _, err = store.ThreadOperation(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	a, _, err := store.Accept(t.Context(), threadAcceptance(t, store, thread, "rework"), "rework")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := store.Thread(t.Context(), thread.WorkspaceID, thread.ID)
	if got.ReviewStatus != api.ThreadReviewPending || got.ActiveTurnCount != 1 || got.LastTurnStatus != "queued" {
		t.Fatalf("new work retained approval=%+v", got)
	}
	if err = store.Start(t.Context(), thread.WorkspaceID, thread.ID, a.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = store.AppendNative(t.Context(), thread.WorkspaceID, thread.ID, a.Turn.ID, native.Event{Sequence: 1, Kind: "completed", Text: "完成"}); err != nil {
		t.Fatal(err)
	}
	got, _ = store.Thread(t.Context(), thread.WorkspaceID, thread.ID)
	if got.ReviewStatus != api.ThreadReviewPending || got.ActiveTurnCount != 0 || got.LastTurnStatus != "succeeded" {
		t.Fatalf("completion approved=%+v", got)
	}
}
