package agentconversation

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type threadWorkspaceStub struct {
	prepare            func(context.Context, api.Thread) (api.Thread, error)
	cleanup            func(context.Context, api.Thread, bool) (api.Thread, error)
	prepares, cleanups int
}

func (w *threadWorkspaceStub) Prepare(ctx context.Context, thread api.Thread) (api.Thread, error) {
	w.prepares++
	if w.prepare != nil {
		return w.prepare(ctx, thread)
	}
	thread.RootPath = filepath.Join(thread.Context.Project.RootPath, "threads", thread.Name)
	for index := range thread.Repositories {
		thread.Repositories[index].Head = "frozen-head"
		thread.Repositories[index].WorktreePath = filepath.Join(thread.RootPath, "repositories", thread.Repositories[index].Path)
	}
	return thread, nil
}

func (w *threadWorkspaceStub) Cleanup(ctx context.Context, thread api.Thread, discard bool) (api.Thread, error) {
	w.cleanups++
	if w.cleanup != nil {
		return w.cleanup(ctx, thread, discard)
	}
	return thread, nil
}

func threadFixture(t *testing.T, store *Store) (api.Project, api.Conversation, *threadWorkspaceStub) {
	t.Helper()
	project := createProjectFixture(t, store, "thread-project")
	parent := fixture("parent").Conversation
	parent.ProjectID, parent.EnvironmentGeneration = project.ID, 7
	parent, err := store.Prepare(t.Context(), parent)
	if err != nil {
		t.Fatal(err)
	}
	workspace := &threadWorkspaceStub{}
	store.SetThreadWorkspace(workspace)
	return currentProjectFixture(t, store, project.ID), parent, workspace
}

func threadCreateRequest(project api.Project, parent api.Conversation, id string, repositories ...string) api.Request {
	return api.Request{Operation: "project.thread.create", WorkspaceID: project.WorkspaceID, ProjectID: project.ID, ConversationID: id, IdempotencyKey: id + "-create", Value: encode(api.ThreadCreate{ParentConversationID: parent.ID, Title: "实现变更", Objective: "完成交付并验证", Repositories: repositories})}
}

func createThreadFixture(t *testing.T, store *Store, q api.Request) api.Thread {
	t.Helper()
	value, err := store.ThreadOperation(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	return value.(api.Thread)
}

func threadAcceptance(t *testing.T, store *Store, thread api.Thread, suffix string) api.Accept {
	t.Helper()
	value := fixture(thread.ID + "-" + suffix)
	var err error
	value.Conversation, err = store.Binding(t.Context(), thread.WorkspaceID, thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	value.CreateConversation = false
	value.Message.ConversationID = thread.ID
	value.Turn.ConversationID = thread.ID
	return value
}

func managedThreadAcceptance(t *testing.T, store *Store, thread api.Thread, suffix string) api.Accept {
	t.Helper()
	input := threadAcceptance(t, store, thread, suffix)
	var source string
	err := store.db.QueryRowContext(t.Context(), `SELECT id FROM turns WHERE conversation=? AND status='running' ORDER BY ordinal LIMIT 1`, thread.ParentConversationID).Scan(&source)
	if errors.Is(err, sql.ErrNoRows) {
		parent, bindErr := store.Binding(t.Context(), thread.WorkspaceID, thread.ParentConversationID)
		if bindErr != nil {
			t.Fatal(bindErr)
		}
		source = parentThreadSource(t, store, parent).ID
	} else if err != nil {
		t.Fatal(err)
	}
	input.ThreadSourceTurnID = source
	input.ThreadWorkItemID = thread.WorkItemID
	input.ThreadOperationRevision = thread.OperationRevision
	return input
}

func TestThreadCreatesIndependentConversationAndFreezesProject(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, workspace := threadFixture(t, store)
	memory := api.ProjectMemory{ID: "fact", ProjectID: project.ID, Title: "约定", Content: "创建前事实"}
	_, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.upsert", WorkspaceID: project.WorkspaceID, ProjectID: project.ID, IdempotencyKey: "memory", Value: encode(memory)})
	if err != nil {
		t.Fatal(err)
	}
	q := threadCreateRequest(project, parent, "thread-one", "repo-a", "nested/repo-b")
	thread := createThreadFixture(t, store, q)
	if thread.State != api.ThreadActive || thread.ReviewStatus != api.ThreadReviewPending || len(thread.Repositories) != 2 || len(thread.Context.Memories) != 0 {
		t.Fatalf("thread=%+v", thread)
	}
	child, err := store.Binding(t.Context(), project.WorkspaceID, thread.ID)
	if err != nil || child.ThreadID != thread.ID || child.ParentConversationID != parent.ID || child.RuntimeID != "pi" || thread.RuntimeID != "pi" || child.EnvironmentGeneration != 7 {
		t.Fatalf("child=%+v %v", child, err)
	}
	detail, err := store.Detail(t.Context(), project.WorkspaceID, thread.ID)
	if err != nil || len(detail.Messages) != 0 || len(detail.Turns) != 0 {
		t.Fatalf("unexpected forked history: %+v %v", detail, err)
	}
	updated := thread.Context.Project
	updated.Instructions = "创建后新规则"
	_, err = store.ProjectOperation(t.Context(), api.Request{Operation: "project.update", WorkspaceID: project.WorkspaceID, ProjectID: project.ID, IdempotencyKey: "change", ExpectedRevision: updated.Revision, Value: encode(updated)})
	if err != nil {
		t.Fatal(err)
	}
	memory.Content = "创建后新事实"
	if _, err = store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.upsert", WorkspaceID: project.WorkspaceID, ProjectID: project.ID, IdempotencyKey: "memory-change", ExpectedRevision: 1, Value: encode(memory)}); err != nil {
		t.Fatal(err)
	}
	accept := threadAcceptance(t, store, thread, "send")
	accept.Turn.Instructions = &api.InstructionSnapshot{Sources: []api.InstructionSource{{Kind: "personal", Content: "个人约定", Enabled: true}, {Kind: "project", Content: "创建后新规则", Enabled: true}}}
	a, _, err := store.Accept(t.Context(), accept, "send")
	if err != nil {
		t.Fatal(err)
	}
	if a.Turn.Instructions.Sources[1].Content != project.Instructions {
		t.Fatalf("instructions=%+v", a.Turn.Instructions)
	}
	context, err := store.threadRuntimeContext(t.Context(), project.WorkspaceID, child)
	if err != nil || context.Project.Instructions == updated.Instructions || !strings.Contains(context.Project.Instructions, thread.Objective) || len(context.Memories) != 0 || context.Project.RootPath != thread.RootPath {
		t.Fatalf("context=%+v %v", context, err)
	}
	replay := createThreadFixture(t, store, q)
	if replay.ID != thread.ID || workspace.prepares != 1 || replay.LastTurnStatus != "queued" || replay.ActiveTurnCount != 1 {
		t.Fatalf("replay=%+v count=%d", replay, workspace.prepares)
	}
	q.Value = encode(api.ThreadCreate{ParentConversationID: parent.ID, Title: "不同内容", Objective: "冲突"})
	if _, err = store.ThreadOperation(t.Context(), q); !errors.Is(err, ErrConflict) {
		t.Fatalf("reused key=%v", err)
	}
	if err = store.Delete(t.Context(), project.WorkspaceID, parent.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("parent deletion=%v", err)
	}
	if err = store.Delete(t.Context(), project.WorkspaceID, thread.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("thread deletion=%v", err)
	}
}

func TestThreadZeroRepositoriesAndMainBinding(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	q := api.Request{Operation: "project.main.bind", WorkspaceID: project.WorkspaceID, ProjectID: project.ID, IdempotencyKey: "main", Value: encode(map[string]string{"conversationId": parent.ID})}
	value, err := store.ProjectOperation(t.Context(), q)
	if err != nil || value.(api.Project).MainConversationID != parent.ID {
		t.Fatalf("bind=%+v %v", value, err)
	}
	if _, err = store.ProjectOperation(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "zero"))
	if thread.Repositories == nil || len(thread.Repositories) != 0 {
		t.Fatalf("zero=%+v", thread.Repositories)
	}
	another := parent
	another.ID = "other-parent"
	if saved, prepareErr := store.Prepare(t.Context(), another); prepareErr != nil || saved.ID != parent.ID {
		t.Fatalf("main reuse: %+v %v", saved, prepareErr)
	}
	if _, err = store.ThreadOperation(t.Context(), threadCreateRequest(project, another, "other")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("main overwritten=%v", err)
	}
	q.IdempotencyKey, q.Value = "other-main", encode(map[string]string{"conversationId": another.ID})
	if _, err = store.ProjectOperation(t.Context(), q); !errors.Is(err, ErrNotFound) {
		t.Fatalf("main bind overwritten=%v", err)
	}
	child, _ := store.Binding(t.Context(), project.WorkspaceID, thread.ID)
	if _, err = store.ThreadOperation(t.Context(), threadCreateRequest(project, child, "nested")); !errors.Is(err, ErrConflict) {
		t.Fatalf("nested thread=%v", err)
	}
}

func TestThreadValidationAndIsolation(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "private"))
	for _, repository := range []string{"", ".", "..", "../outside", "/root", "a/../b", "a\\b", "a\x00b", "a\nb", strings.Repeat("r", 1025)} {
		q := threadCreateRequest(project, parent, "bad-repo", repository)
		if _, err := store.ThreadOperation(t.Context(), q); !errors.Is(err, ErrInvalid) {
			t.Fatalf("repository %q=%v", repository, err)
		}
	}
	q := threadCreateRequest(project, parent, "duplicate", "repo", "repo")
	if _, err := store.ThreadOperation(t.Context(), q); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate=%v", err)
	}
	if _, err := store.Thread(t.Context(), "other-workspace", thread.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross workspace=%v", err)
	}
	if _, err := store.Thread(t.Context(), "workspace", parent.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("non-thread=%v", err)
	}
	if _, err := store.Thread(t.Context(), "", thread.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid workspace=%v", err)
	}
	q = api.Request{Operation: "project.thread.get", WorkspaceID: "workspace", ProjectID: "other-project", ConversationID: thread.ID}
	if _, err := store.ThreadOperation(t.Context(), q); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross project=%v", err)
	}
	q.Operation = "project.thread.list"
	q.ProjectID = project.ID
	value, err := store.ThreadOperation(t.Context(), q)
	if err != nil || len(value.([]api.Thread)) != 1 {
		t.Fatalf("list=%+v %v", value, err)
	}
	q.Operation = "project.thread.unsupported"
	if _, err := store.ThreadOperation(t.Context(), q); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown=%v", err)
	}
	if _, err := Open(store.root, "other-owner"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("owner=%v", err)
	}
}
