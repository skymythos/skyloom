package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestThreadCommandsRejectInvalidScopesRevisionsAndPayloads(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, workspace := threadFixture(t, store)
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "bounds"))
	create := threadCreateRequest(project, parent, "invalid")
	for _, value := range []json.RawMessage{json.RawMessage(`{`), encode(api.ThreadCreate{ParentConversationID: parent.ID, Objective: "目标"}), encode(api.ThreadCreate{ParentConversationID: parent.ID, Title: "标题"}), encode(api.ThreadCreate{ParentConversationID: parent.ID, Title: strings.Repeat("长", 161), Objective: "目标"})} {
		create.Value = value
		if _, err := store.ThreadOperation(t.Context(), create); !errors.Is(err, ErrInvalid) {
			t.Fatalf("bad create=%v", err)
		}
	}
	create = threadCreateRequest(project, parent, thread.ID)
	create.IdempotencyKey = "another-key"
	if _, err := store.ThreadOperation(t.Context(), create); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate conversation=%v", err)
	}
	create = threadCreateRequest(project, parent, "missing-parent")
	create.Value = encode(api.ThreadCreate{ParentConversationID: "absent", Title: "标题", Objective: "目标"})
	if _, err := store.ThreadOperation(t.Context(), create); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing parent=%v", err)
	}
	create = threadCreateRequest(project, parent, "missing-project")
	create.ProjectID = "absent-project"
	if _, err := store.ThreadOperation(t.Context(), create); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing project=%v", err)
	}
	for _, operation := range []string{"project.thread.cleanup", "project.thread.review"} {
		q := api.Request{Operation: operation, WorkspaceID: thread.WorkspaceID, ProjectID: thread.ProjectID, ConversationID: thread.ID, IdempotencyKey: "bad-op", Value: json.RawMessage(`{`)}
		if _, err := store.ThreadOperation(t.Context(), q); !errors.Is(err, ErrInvalid) {
			t.Fatalf("malformed %s=%v", operation, err)
		}
	}
	q := cleanupRequest(thread, "stale", false)
	q.Value = encode(api.ThreadCleanup{ExpectedRevision: thread.Revision + 1})
	if _, err := store.ThreadOperation(t.Context(), q); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale cleanup=%v", err)
	}
	q = cleanupRequest(thread, "absent", false)
	q.ConversationID = "absent"
	if _, err := store.ThreadOperation(t.Context(), q); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing cleanup=%v", err)
	}
	q = api.Request{Operation: "project.thread.review", WorkspaceID: thread.WorkspaceID, ProjectID: thread.ProjectID, ConversationID: thread.ID, IdempotencyKey: "review-bad", Value: encode(api.ThreadReview{Status: api.ThreadReviewAccepted, ExpectedRevision: thread.Revision + 1})}
	if _, err := store.ThreadOperation(t.Context(), q); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale review=%v", err)
	}
	q.ConversationID = "absent"
	if _, err := store.ThreadOperation(t.Context(), q); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing review=%v", err)
	}
	store.SetThreadWorkspace(nil)
	if _, err := store.ThreadOperation(t.Context(), threadCreateRequest(project, parent, "unavailable")); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("create unavailable=%v", err)
	}
	if _, err := store.ThreadOperation(t.Context(), cleanupRequest(thread, "unavailable", false)); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("cleanup unavailable=%v", err)
	}
	store.SetThreadWorkspace(workspace)
	q = api.Request{Operation: "project.thread.list", WorkspaceID: thread.WorkspaceID, ProjectID: "absent"}
	if _, err := store.ThreadOperation(t.Context(), q); !errors.Is(err, ErrNotFound) {
		t.Fatalf("absent list=%v", err)
	}
	q.WorkspaceID = ""
	if _, err := store.ThreadOperation(t.Context(), q); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid list=%v", err)
	}
}

func TestThreadPreparationAndCleaningRejectAllWriteEntrypoints(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, workspace := threadFixture(t, store)
	workspace.prepare = func(ctx context.Context, current api.Thread) (api.Thread, error) {
		q := cleanupRequest(current, "preparing-cleanup", false)
		// ThreadOperation 的生命周期锁由本轮持有，事务准入单独核对执行屏障。
		if _, _, err := store.admitThreadCleanup(ctx, q, api.ThreadCleanup{ExpectedRevision: current.Revision}); !errors.Is(err, ErrConflict) {
			t.Fatalf("cleaned preparing=%v", err)
		}
		return current, nil
	}
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "readonly"))
	workspace.cleanup = nil
	if _, err := store.ThreadOperation(t.Context(), cleanupRequest(thread, "clean", false)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DirectDispatch(t.Context(), thread.WorkspaceID, thread.ID, "no-dispatch", directRequest("member", "no-dispatch")); !errors.Is(err, ErrConflict) {
		t.Fatalf("cleaned dispatch=%v", err)
	}
	recommendation := encode(map[string]any{"id": "late-member-recommendation", "workspaceId": thread.WorkspaceID, "conversationId": thread.ID, "userId": "owner", "status": "pending", "revision": 1, "_idempotencyKey": "late-member"})
	event := encode(map[string]string{"id": "late-member-event", "conversationId": thread.ID, "actorUserId": "owner"})
	if _, err := store.Collaboration(t.Context(), thread.WorkspaceID, thread.ID, "members.recommend", api.Collaboration{Key: "late-member", Value: recommendation, Event: event}); !errors.Is(err, ErrConflict) {
		t.Fatalf("cleaned member recommendation=%v", err)
	}
	forged := parent
	forged.ID, forged.ThreadID = "forged", "forged"
	if _, err := store.Prepare(t.Context(), forged); !errors.Is(err, ErrInvalid) {
		t.Fatalf("forged prepare=%v", err)
	}
	accept := fixture("forged-accept")
	accept.Conversation.ThreadID = accept.Conversation.ID
	if _, _, err := store.Accept(t.Context(), accept, "forged-accept"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("forged accept=%v", err)
	}
}

func TestThreadMainBindingCannotReassignCrossProjectOrKind(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	other := createProjectFixture(t, store, "other-project")
	q := api.Request{Operation: "project.main.bind", WorkspaceID: project.WorkspaceID, ProjectID: project.ID, IdempotencyKey: "bad-bind", Value: encode(map[string]string{"conversationId": ""})}
	if _, err := store.ProjectOperation(t.Context(), q); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid bind=%v", err)
	}
	q.Value = encode(map[string]string{"conversationId": "missing"})
	if _, err := store.ProjectOperation(t.Context(), q); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing bind=%v", err)
	}
	q.ProjectID, q.Value = "missing-project", encode(map[string]string{"conversationId": parent.ID})
	if _, err := store.ProjectOperation(t.Context(), q); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing bind project=%v", err)
	}
	q.ProjectID = other.ID
	if _, err := store.ProjectOperation(t.Context(), q); !errors.Is(err, ErrConflict) {
		t.Fatalf("cross-project bind=%v", err)
	}
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "bound-main"))
	q.ProjectID, q.Value = project.ID, encode(map[string]string{"conversationId": thread.ID})
	if _, err := store.ProjectOperation(t.Context(), q); !errors.Is(err, ErrConflict) {
		t.Fatalf("thread main bind=%v", err)
	}
	current := thread.Context.Project
	current.Kind = "repository"
	_, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.update", WorkspaceID: current.WorkspaceID, ProjectID: current.ID, IdempotencyKey: "change-kind", ExpectedRevision: current.Revision, Value: encode(current)})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("kind changed=%v", err)
	}
	if err = store.Delete(t.Context(), parent.WorkspaceID, parent.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("main deleted=%v", err)
	}
}

func TestThreadCleanupRejectsUnsettledMembersAndRecoversAfterRestart(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, workspace := threadFixture(t, store)
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "member-busy"))
	member := encode(map[string]any{"id": "thread-member", "workspaceId": thread.WorkspaceID, "conversationId": thread.ID, "userId": "owner", "status": "input_required"})
	if _, err := store.db.Exec(`INSERT INTO collaboration(id,conversation,kind,revision,document) VALUES(?,?,'member',1,?)`, "thread-member", thread.ID, member); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ThreadOperation(t.Context(), cleanupRequest(thread, "busy-member", false)); !errors.Is(err, ErrActive) {
		t.Fatalf("member not fenced=%v", err)
	}
	if workspace.cleanups != 0 {
		t.Fatal("unsettled member filesystem touched")
	}
	if _, err := store.db.Exec(`UPDATE collaboration SET document=json_set(document,'$.status','ready') WHERE id='thread-member'`); err != nil {
		t.Fatal(err)
	}
	workspace.cleanup = func(_ context.Context, current api.Thread, _ bool) (api.Thread, error) {
		return current, errors.New("disk unavailable")
	}
	q := cleanupRequest(thread, "restart-cleanup", true)
	if _, err := store.ThreadOperation(t.Context(), q); err == nil {
		t.Fatal("cleanup failure hidden")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(store.root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	reopened.SetThreadWorkspace(&threadWorkspaceStub{})
	value, err := reopened.ThreadOperation(t.Context(), q)
	if err != nil || value.(api.Thread).State != api.ThreadCleaned {
		t.Fatalf("restart cleanup=%+v %v", value, err)
	}
}

func TestThreadPreparingRemainsQueryableWhileFilesystemIsBusy(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, workspace := threadFixture(t, store)
	entered, release := make(chan struct{}), make(chan struct{})
	workspace.prepare = func(ctx context.Context, thread api.Thread) (api.Thread, error) {
		close(entered)
		select {
		case <-release:
			return thread, nil
		case <-ctx.Done():
			return thread, ctx.Err()
		}
	}
	q := threadCreateRequest(project, parent, "busy-fs")
	finished := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	go func() { _, err := store.ThreadOperation(ctx, q); finished <- err }()
	<-entered
	get := q
	get.Operation = "project.thread.get"
	value, err := store.ThreadOperation(ctx, get)
	if err != nil || value.(api.Thread).State != api.ThreadPreparing {
		t.Fatalf("preparing query blocked or wrong: %+v %v", value, err)
	}
	list := get
	list.Operation = "project.thread.list"
	value, err = store.ThreadOperation(ctx, list)
	if err != nil || len(value.([]api.Thread)) != 1 {
		t.Fatalf("preparing list=%+v %v", value, err)
	}
	close(release)
	if err = <-finished; err != nil {
		t.Fatal(err)
	}
}

func TestThreadSourceRequiresRunningParentAndReceiptsNeverMixKinds(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	source := parentThreadSource(t, store, parent)
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "mixed"))
	input := threadAcceptance(t, store, thread, "completed")
	input.ThreadSourceTurnID = source.ID
	a, _, err := store.Accept(t.Context(), input, "completed")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Start(t.Context(), thread.WorkspaceID, thread.ID, a.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = store.AppendNative(t.Context(), thread.WorkspaceID, thread.ID, a.Turn.ID, native.Event{Sequence: 1, Kind: "delta", Text: "输出"}); err != nil {
		t.Fatal(err)
	}
	if err = store.AppendNative(t.Context(), thread.WorkspaceID, thread.ID, a.Turn.ID, native.Event{Sequence: 2, Kind: "completed"}); err != nil {
		t.Fatal(err)
	}
	if err = store.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, source.ID, native.Event{Sequence: 1, Kind: "completed", Text: "交接"}); err != nil {
		t.Fatal(err)
	}
	input = threadAcceptance(t, store, thread, "late-source")
	input.ThreadSourceTurnID = source.ID
	if _, _, err = store.Accept(t.Context(), input, "late-source"); !errors.Is(err, ErrConflict) {
		t.Fatalf("non-running source=%v", err)
	}
	member := api.CollaborationReceipt{ID: "member-receipt", WorkspaceID: parent.WorkspaceID, ConversationID: parent.ID, SourceTurnID: source.ID, Status: "ready", Text: "成员结果"}
	if _, err = store.db.Exec(`INSERT INTO collaboration_receipts(id,conversation,document) VALUES(?,?,?)`, member.ID, parent.ID, encode(member)); err != nil {
		t.Fatal(err)
	}
	pending, err := store.PendingCollaboration(t.Context())
	if err != nil || len(pending) != 1 || len(pending[0].Receipts) != 1 || pending[0].Receipts[0].Kind != "project_thread" {
		t.Fatalf("mixed batch=%+v %v", pending, err)
	}
	if pending[0].Receipts[0].Text == "" {
		t.Fatal("empty completed receipt")
	}
}
