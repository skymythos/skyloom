package project

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestDevelopmentProjectRootRejectsSymlinkAncestorBeforeCreatingOutside(t *testing.T) {
	t.Parallel()
	workspaceRoot := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(workspaceRoot, "projects")); err != nil {
		t.Fatal(err)
	}
	_, err := DevelopmentProjectRootResolver(workspaceRoot)(context.Background(), "workspace", "project", "")
	if err == nil {
		t.Fatal("resolver accepted symbolic-link ancestor")
	}
	if _, err := os.Stat(filepath.Join(outside, "workspace", "project")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("resolver created outside authorized root: %v", err)
	}
}

func TestProjectDirectoryResolutionDoesNotRecreateDeletedBinding(t *testing.T) {
	t.Parallel()
	workspaceRoot := t.TempDir()
	base := filepath.Join(workspaceRoot, "projects", "workspace")
	project := filepath.Join(base, "project")
	if _, err := prepareDevelopmentProjectDirectory(base, project, true); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(project); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareDevelopmentProjectDirectory(base, project, false); err == nil {
		t.Fatal("deleted bound project directory was recreated")
	}
	if _, err := os.Stat(project); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted directory reappeared: %v", err)
	}
}

func TestDevelopmentProjectRootOnlyCreatesDefaultPath(t *testing.T) {
	t.Parallel()
	workspaceRoot := t.TempDir()
	resolver := DevelopmentProjectRootResolver(workspaceRoot)
	existing := filepath.Join(workspaceRoot, "projects", "workspace", "existing")
	if err := os.MkdirAll(existing, 0o750); err != nil {
		t.Fatal(err)
	}
	canonicalExisting, err := filepath.EvalSymlinks(existing)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := resolver(t.Context(), "workspace", "project", existing)
	if err != nil || resolved != canonicalExisting {
		t.Fatalf("existing directory = %q, %v", resolved, err)
	}
	missing := filepath.Join(workspaceRoot, "projects", "workspace", "missing")
	if _, err = resolver(t.Context(), "workspace", "project", missing); err == nil {
		t.Fatal("missing requested directory was accepted")
	}
	if _, err = os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing requested directory was created: %v", err)
	}
	defaultPath, err := resolver(t.Context(), "workspace", "project", "")
	canonicalDefault, canonicalErr := filepath.EvalSymlinks(filepath.Join(workspaceRoot, "projects", "workspace", "project"))
	if err != nil || canonicalErr != nil || defaultPath != canonicalDefault {
		t.Fatalf("default path = %q, %v", defaultPath, err)
	}
}

func TestProjectDirectoryResolverRejectsChangingExistingConversationProject(t *testing.T) {
	t.Parallel()
	workspaceRoot := t.TempDir()
	storeRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := conversations.Open(storeRoot, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.SetProjectRootResolver(DevelopmentProjectRootResolver(workspaceRoot))
	for _, id := range []string{"project-a", "project-b"} {
		project := api.Project{ID: id, UserID: "owner", WorkspaceID: "workspace", Name: id}
		if _, err = store.ProjectOperation(t.Context(), api.Request{Operation: "project.create", WorkspaceID: "workspace", ProjectID: id, IdempotencyKey: "create-" + id, Value: projectValue(t, project)}); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
	}
	now := time.Now().UTC()
	conversation := api.Conversation{ID: "conversation", UserID: "owner", WorkspaceID: "workspace", ProjectID: "project-a", Type: "agent_session", Title: "项目会话", RuntimeID: "codex", AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 1, ActionMode: "automatic", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now}
	if _, err = store.Prepare(t.Context(), conversation); err != nil {
		t.Fatal(err)
	}
	_, err = ProjectDirectoryResolverForStore(store, workspaceRoot)(t.Context(), "workspace", conversation.ID, "project-b")
	if !errors.Is(err, conversations.ErrConflict) {
		t.Fatalf("changing existing project error = %v, want conflict", err)
	}
}

func TestProjectIDERootResolverKeepsProjectlessConversationWorkspace(t *testing.T) {
	t.Parallel()
	workspaceRoot := t.TempDir()
	storeRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := conversations.Open(storeRoot, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now().UTC()
	conversation := api.Conversation{ID: "conversation", UserID: "owner", WorkspaceID: "workspace", Type: "agent_session", Title: "兼容会话", RuntimeID: "codex", AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 1, ActionMode: "automatic", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now}
	if _, err = store.Prepare(t.Context(), conversation); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(workspaceRoot, "sessions", "workspace", conversation.ID)
	if _, resolveErr := ProjectIDERootResolver(store, workspaceRoot)(t.Context(), "workspace", conversation.ID, ""); !errors.Is(resolveErr, os.ErrNotExist) {
		t.Fatalf("missing prepared root: %v", resolveErr)
	}
	if _, statErr := os.Stat(want); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("read-only resolver created root: %v", statErr)
	}
	if !prepareWorkspaceDirectory(want, want, true) {
		t.Fatal("explicit workspace preparation failed")
	}
	root, err := ProjectIDERootResolver(store, workspaceRoot)(t.Context(), "workspace", conversation.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if root != want {
		t.Fatalf("root = %q, want %q", root, want)
	}
	for _, name := range []string{"inputs", "repositories", "artifacts", ".fusion"} {
		if info, statErr := os.Stat(filepath.Join(root, name)); statErr != nil || !info.IsDir() {
			t.Fatalf("workspace directory %s: %v", name, statErr)
		}
	}
	missingRoot := filepath.Join(workspaceRoot, "sessions", "workspace", "missing")
	if _, err = ProjectIDERootResolver(store, workspaceRoot)(t.Context(), "workspace", "missing", ""); !errors.Is(err, conversations.ErrNotFound) {
		t.Fatalf("missing conversation error = %v, want not found", err)
	}
	if _, err = os.Stat(missingRoot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing conversation created a workspace: %v", err)
	}
}

func projectValue(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// 已取消的请求既不创建默认目录，也不继续解析已绑定目录。
func TestDevelopmentProjectRootHonorsCancellation(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	existing := filepath.Join(root, "projects", "workspace", "existing")
	if err := os.MkdirAll(existing, 0o750); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	resolve := DevelopmentProjectRootResolver(root)
	for _, requested := range []string{"", existing} {
		resolved, err := resolve(ctx, "workspace", "project", requested)
		if !errors.Is(err, context.Canceled) || resolved != "" {
			t.Fatalf("canceled resolution: %q %v", resolved, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "projects", "workspace", "project")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled request created default path: %v", err)
	}
}

// 讨论在统一列表中有 Thread 投影，但文件与执行仍使用项目共享目录。
func TestDiscussionProjectionKeepsProjectDirectory(t *testing.T) {
	t.Parallel()
	workspaceRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	storeRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := conversations.Open(storeRoot, "owner")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	backend, err := recordstest.New(recordstest.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	store.SetProjectMemoryBackend(backend)
	store.SetProjectRootResolver(DevelopmentProjectRootResolver(workspaceRoot))
	p := api.Project{ID: "project", UserID: "owner", WorkspaceID: "workspace", Name: "项目"}
	value, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.create", WorkspaceID: p.WorkspaceID, ProjectID: p.ID, IdempotencyKey: "project", Value: projectValue(t, p)})
	if err != nil {
		t.Fatal(err)
	}
	p = value.(api.Project)
	now := time.Now().UTC()
	c := api.Conversation{ID: "discussion", UserID: "owner", WorkspaceID: p.WorkspaceID, ProjectID: p.ID, ProjectRole: "discussion", Type: "agent_session", Title: "讨论", RuntimeID: "codex", EnvironmentGeneration: 1, ActionMode: "automatic", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now}
	if _, err = store.Prepare(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	root, err := ThreadExecutionRootResolver(store, workspaceRoot)(t.Context(), p.WorkspaceID, c.ID, p.ID)
	if err != nil || root != p.RootPath {
		t.Fatalf("discussion root=%q want=%q %v", root, p.RootPath, err)
	}
	if _, found, err := threadDirectory(t.Context(), store, workspaceRoot, p.WorkspaceID, c.ID); err != nil || found {
		t.Fatalf("discussion treated as execution directory: %v %v", found, err)
	}
	if _, err = os.Stat(filepath.Join(workspaceRoot, "threads")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("discussion created execution workspace: %v", err)
	}
}
