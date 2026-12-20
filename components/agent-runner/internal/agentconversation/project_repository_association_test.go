package agentconversation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func projectAssociationRequest(project api.Project, repository string, associated bool, key string) api.Request {
	return api.Request{Operation: "project.repository.associate", WorkspaceID: project.WorkspaceID, ProjectID: project.ID, IdempotencyKey: key, Value: encode(api.ProjectRepositoryAssociation{RepositoryPath: repository, Associated: associated, ExpectedRevision: project.Revision})}
}

func applyProjectAssociation(t *testing.T, store *Store, request api.Request) api.Project {
	t.Helper()
	value, err := store.ProjectOperation(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	return value.(api.Project)
}

func TestProjectRepositoryAssociationsPersistWithoutDeletingCheckoutOrChangingOldThread(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "old-thread", "repo-a", "repo-b"))
	project = thread.Context.Project
	checkout := filepath.Join(project.RootPath, "repositories", "repo-a", "keep.txt")
	if err := os.MkdirAll(filepath.Dir(checkout), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(checkout, []byte("existing checkout"), 0600); err != nil {
		t.Fatal(err)
	}
	first := projectAssociationRequest(project, "repo-a", false, "detach-a")
	project = applyProjectAssociation(t, store, first)
	if !reflect.DeepEqual(project.DetachedRepositories, []string{"repo-a"}) {
		t.Fatalf("detach=%+v", project)
	}
	replayed := applyProjectAssociation(t, store, first)
	if replayed.Revision != project.Revision {
		t.Fatalf("replay changed revision=%+v", replayed)
	}
	conflict := first
	conflict.Value = encode(api.ProjectRepositoryAssociation{RepositoryPath: "repo-a", Associated: true, ExpectedRevision: thread.Context.Project.Revision})
	if _, err := store.ProjectOperation(t.Context(), conflict); !errors.Is(err, ErrConflict) {
		t.Fatalf("same key changed=%v", err)
	}
	stale := projectAssociationRequest(thread.Context.Project, "repo-b", false, "stale")
	if _, err := store.ProjectOperation(t.Context(), stale); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale=%v", err)
	}
	project = applyProjectAssociation(t, store, projectAssociationRequest(project, "repo-b", false, "detach-b"))
	if !reflect.DeepEqual(project.DetachedRepositories, []string{"repo-a", "repo-b"}) {
		t.Fatalf("zero associated=%+v", project)
	}
	if _, err := store.ThreadOperation(t.Context(), threadCreateRequest(project, parent, "new-detached", "repo-a")); !errors.Is(err, ErrConflict) {
		t.Fatalf("new thread selected detached=%v", err)
	}
	old, err := store.Thread(t.Context(), thread.WorkspaceID, thread.ID)
	if err != nil || len(old.Repositories) != 2 || len(old.Context.Project.DetachedRepositories) != 0 {
		t.Fatalf("old thread drifted=%+v %v", old, err)
	}
	if _, _, err = store.Accept(t.Context(), threadAcceptance(t, store, old, "continue"), "continue"); err != nil {
		t.Fatalf("old thread blocked=%v", err)
	}
	zero := createThreadFixture(t, store, threadCreateRequest(project, parent, "no-repositories"))
	if !reflect.DeepEqual(zero.Context.Project.DetachedRepositories, project.DetachedRepositories) || len(zero.Repositories) != 0 {
		t.Fatalf("frozen exclusions=%+v", zero)
	}
	update := project
	update.DetachedRepositories = nil
	value, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.update", WorkspaceID: project.WorkspaceID, ProjectID: project.ID, IdempotencyKey: "cannot-erase", ExpectedRevision: project.Revision, Value: encode(update)})
	if err != nil || !reflect.DeepEqual(value.(api.Project).DetachedRepositories, project.DetachedRepositories) {
		t.Fatalf("generic update erased exclusions=%+v %v", value, err)
	}
	project = value.(api.Project)
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(store.root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	project = applyProjectAssociation(t, reopened, projectAssociationRequest(project, "repo-a", true, "restore-a"))
	if !reflect.DeepEqual(project.DetachedRepositories, []string{"repo-b"}) {
		t.Fatalf("restore=%+v", project)
	}
	project = applyProjectAssociation(t, reopened, projectAssociationRequest(project, "repo-b", true, "restore-b"))
	if len(project.DetachedRepositories) != 0 {
		t.Fatalf("all restored=%+v", project)
	}
	data, err := os.ReadFile(checkout)
	if err != nil || string(data) != "existing checkout" {
		t.Fatalf("checkout touched=%q %v", data, err)
	}
	frozen, err := reopened.Thread(t.Context(), zero.WorkspaceID, zero.ID)
	if err != nil || len(frozen.Context.Project.DetachedRepositories) != 2 {
		t.Fatalf("frozen context changed after restore=%+v %v", frozen, err)
	}
}

func TestProjectRepositoryAssociationRejectsInvalidScopesAndArchivedProjects(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, _, _ := threadFixture(t, store)
	for _, repository := range []string{"", "../outside", "/absolute", "repositories/repo", "a\\b", "a\nb"} {
		if _, err := store.ProjectOperation(t.Context(), projectAssociationRequest(project, repository, false, repository+"key")); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid %q=%v", repository, err)
		}
	}
	q := projectAssociationRequest(project, "repo", false, "cross-workspace")
	q.WorkspaceID = "foreign"
	if _, err := store.ProjectOperation(t.Context(), q); !errors.Is(err, ErrNotFound) {
		t.Fatalf("workspace=%v", err)
	}
	project.Archived = true
	value, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.update", WorkspaceID: project.WorkspaceID, ProjectID: project.ID, ExpectedRevision: project.Revision, IdempotencyKey: "archive", Value: encode(project)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.ProjectOperation(t.Context(), projectAssociationRequest(value.(api.Project), "repo", false, "archived")); !errors.Is(err, ErrConflict) {
		t.Fatalf("archive=%v", err)
	}
}

func TestThreadRenameSynchronizesConversationAndRejectsCleanupHistory(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, workspace := threadFixture(t, store)
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "rename"))
	conversation, err := store.Rename(t.Context(), thread.WorkspaceID, thread.ID, "  新标题  ")
	if err != nil {
		t.Fatal(err)
	}
	thread, err = store.Thread(t.Context(), thread.WorkspaceID, thread.ID)
	if err != nil || thread.Title != conversation.Title || thread.Title != "新标题" || thread.Revision != 3 {
		t.Fatalf("rename mismatch=%+v %+v %v", thread, conversation, err)
	}
	workspace.cleanup = func(ctx context.Context, value api.Thread, _ bool) (api.Thread, error) {
		if _, err := store.Rename(ctx, value.WorkspaceID, value.ID, "清理中不能改名"); !errors.Is(err, ErrConflict) {
			t.Fatalf("cleaning rename=%v", err)
		}
		return value, nil
	}
	if _, err = store.ThreadOperation(t.Context(), cleanupRequest(thread, "cleanup-rename", false)); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Rename(t.Context(), thread.WorkspaceID, thread.ID, "历史不能改名"); !errors.Is(err, ErrConflict) {
		t.Fatalf("cleaned rename=%v", err)
	}
	saved, err := store.Binding(t.Context(), thread.WorkspaceID, thread.ID)
	if err != nil || saved.Title != "新标题" {
		t.Fatalf("rejected rename changed conversation=%+v %v", saved, err)
	}
}
