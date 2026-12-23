package development

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession"
	acpbot "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/acp"
	projectide "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/ide/project"
	projectworkdir "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/project"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"
)

type purgeUnusedLauncher struct{}

func (purgeUnusedLauncher) Launch(context.Context, projectide.LaunchConfig) (projectide.Process, error) {
	return nil, errors.New("unexpected IDE launch")
}
func TestProjectPurgeBootstrapHandlesSharedRootDiscussion(t *testing.T) {
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := agentconversation.Open(filepath.Join(root, "db"), "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	backend, err := recordstest.New(recordstest.Config{Root: filepath.Join(root, "memory")})
	if err != nil {
		t.Fatal(err)
	}
	store.SetProjectMemoryBackend(backend)
	store.SetProjectRootResolver(projectworkdir.DevelopmentProjectRootResolver(root))
	encode := func(v any) json.RawMessage {
		raw, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		return raw
	}
	raw, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.create", WorkspaceID: "workspace", ProjectID: "project", IdempotencyKey: "create", Value: encode(api.Project{ID: "project", WorkspaceID: "workspace", UserID: "owner", Name: "项目", Kind: "project"})})
	if err != nil {
		t.Fatal(err)
	}
	project := raw.(api.Project)
	discussion := api.Conversation{ID: "discussion", UserID: "owner", WorkspaceID: "workspace", ProjectID: project.ID, ProjectRole: "discussion", Type: "agent_session", RuntimeID: "codex", ActionMode: "automatic", ActionModeRevision: 1, EnvironmentGeneration: 1, Title: "讨论", CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if _, err = store.Prepare(t.Context(), discussion); err != nil {
		t.Fatal(err)
	}
	thread, err := store.Thread(t.Context(), "workspace", "discussion")
	if err != nil || thread.RootPath != "" {
		t.Fatalf("discussion %#v %v", thread, err)
	}
	native, err := agentsession.New(agentsession.Config{NativeFactory: acpbot.New, Root: root, OwnerID: "owner", Generation: 1, Commands: map[string][]string{"codex": {"unused"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = native.Close() }()
	ide, err := projectide.NewProjectIDEHost(t.Context(), "owner", 1, filepath.Join(root, "ide"), t.TempDir(), func(context.Context, string, string, string) (string, error) { return project.RootPath, nil }, purgeUnusedLauncher{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ide.Close() }()
	editor, e := projectworkdir.OpenWorkspaceEditor(t.Context(), root, 1)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = editor.Close() }()
	mux := http.NewServeMux()
	_, gate := configureProjectWorkspaceFiles(mux, store, root, "owner", editor, nil)
	configureProjectPurger(store, ide, native, root, gate, editor)
	if response := projectWorkspaceHTTPPreparation(t, mux); response.Code != http.StatusOK {
		t.Fatalf("wired file preparation: %d %s", response.Code, response.Body.String())
	}
	raw, err = store.ProjectOperation(t.Context(), api.Request{Operation: "project.delete", WorkspaceID: "workspace", ProjectID: "project", ExpectedRevision: project.Revision, IdempotencyKey: "archive"})
	if err != nil {
		t.Fatal(err)
	}
	project = raw.(api.Project)
	q := api.Request{Operation: "project.purge.prepare", WorkspaceID: "workspace", ProjectID: "project", ExpectedRevision: project.Revision, IdempotencyKey: "purge", Value: encode(api.ProjectPurgeRequest{ConfirmName: project.Name})}
	if _, err = store.ProjectOperation(t.Context(), q); err != nil {
		t.Fatalf("prepare %v", err)
	}
	if _, err = os.Stat(project.RootPath); err != nil {
		t.Fatal("preflight changed files")
	}
	q.Operation = "project.purge"
	raw, err = store.ProjectOperation(t.Context(), q)
	if err != nil || !raw.(api.ProjectPurgeResult).Purged {
		t.Fatalf("purge %#v %v", raw, err)
	}
	if got := raw.(api.ProjectPurgeResult).ConversationIDs; len(got) != 1 || got[0] != "discussion" {
		t.Fatalf("scope %v", got)
	}
	if response := projectWorkspaceHTTPPreparation(t, mux); response.Code != http.StatusConflict {
		t.Fatalf("late file preparation bypassed wired purge gate: %d %s", response.Code, response.Body.String())
	}
	for _, path := range []string{project.RootPath, filepath.Join(root, "sessions", "workspace", "discussion")} {
		if _, err = os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("files remain %s: %v", path, err)
		}
	}
	if raw, err = store.ProjectOperation(t.Context(), q); err != nil || len(raw.(api.ProjectPurgeResult).ConversationIDs) != 1 {
		t.Fatalf("scope replay %#v %v", raw, err)
	}
}

func projectWorkspaceHTTPPreparation(t *testing.T, handler http.Handler) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/internal/v1/session-workspaces/prepare", strings.NewReader(`{"workspaceId":"workspace","conversationId":"discussion"}`)).WithContext(t.Context())
	request.Header.Set("X-Forwarded-User", "owner")
	request.Header.Set("X-Fusion-Runtime-Generation", "1")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestProjectPurgeQuiescerReleasesReservationsAndChecksThreadRootKinds(t *testing.T) {
	t.Parallel()
	q := newProjectPurgeQuiescer(t)
	root, ide, native := q.root, q.ide, q.native
	projectRoot := filepath.Join(root, "projects", "workspace", "project")
	plan := agentconversation.ProjectPurgePlan{Project: api.Project{ID: "project", WorkspaceID: "workspace", RootPath: projectRoot}, Conversations: []string{"main"}, Threads: []api.Thread{{ID: "active", RootPath: filepath.Join(root, "threads", "workspace", "project", "active")}, {ID: "cleaned", RootPath: filepath.Join(root, ".fusion", "thread-workspaces", "workspace", "cleaned", "archive", "files")}, {ID: "discussion", Kind: "discussion"}}}
	roots, err := purgeIDERoots(root, plan)
	if err != nil || len(roots) != 4 {
		t.Fatalf("root classification %v %v", roots, err)
	}
	release, err := q.acquire(t.Context(), plan)
	if err != nil {
		t.Fatal(err)
	}
	if err = ide.CanPurgeWorkspace(t.Context(), "workspace", projectRoot); err == nil {
		t.Fatal("IDE reservations ignored")
	}
	release()
	reserveNative, err := native.QuiesceConversation(t.Context(), "workspace", "main")
	if err != nil {
		t.Fatal(err)
	}
	if err = native.CanPurgeConversation(t.Context(), "workspace", "main"); err == nil {
		t.Fatal("native reservation ignored")
	}
	if _, err = q.acquire(t.Context(), plan); err == nil {
		t.Fatal("native reservation admitted")
	}
	reserveNative()
	if err = ide.CanPurgeWorkspace(t.Context(), "workspace", projectRoot); err != nil {
		t.Fatalf("partial IDE reservations leaked %v", err)
	}
	bad := plan
	bad.Threads = []api.Thread{{ID: "active", RootPath: "/outside"}}
	if _, err = q.acquire(t.Context(), bad); err == nil {
		t.Fatal("invalid thread root admitted")
	}
	reserveIDE, err := ide.QuiesceWorkspace(t.Context(), "workspace", projectRoot, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = q.acquire(t.Context(), plan); err == nil {
		t.Fatal("IDE reservation admitted")
	}
	reserveIDE()
}

func newProjectPurgeQuiescer(t *testing.T) projectPurgeQuiescer {
	t.Helper()
	root := t.TempDir()
	native, err := agentsession.New(agentsession.Config{NativeFactory: acpbot.New, Root: root, OwnerID: "owner", Generation: 1, Commands: map[string][]string{"codex": {"unused"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = native.Close() })
	projectRoot := filepath.Join(root, "projects", "workspace", "project")
	ide, err := projectide.NewProjectIDEHost(t.Context(), "owner", 1, filepath.Join(root, "ide"), t.TempDir(), func(context.Context, string, string, string) (string, error) { return projectRoot, nil }, purgeUnusedLauncher{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ide.Close() })
	return projectPurgeQuiescer{ide: ide, native: native, root: root}
}

func TestProjectPurgeWaitsForServerWhileRuntimeReservationsRemainHeld(t *testing.T) {
	t.Parallel()
	q := newProjectPurgeQuiescer(t)
	root := filepath.Join(q.root, "projects", "workspace", "project")
	plan := agentconversation.ProjectPurgePlan{Project: api.Project{ID: "project", WorkspaceID: "workspace", RootPath: root}, Conversations: []string{"main"}}
	failure := errors.New("server wrapper did not stop")
	waited := false
	q.wait = func(ctx context.Context, _ agentconversation.ProjectPurgePlan) error {
		waited = true
		if err := q.ide.CanPurgeWorkspace(ctx, "workspace", root); err == nil {
			t.Fatal("server wait ran before IDE reservation")
		}
		if err := q.native.CanPurgeConversation(ctx, "workspace", "main"); err == nil {
			t.Fatal("server wait ran before native reservation")
		}
		return failure
	}
	if _, err := q.acquire(t.Context(), plan); !errors.Is(err, failure) || !waited {
		t.Fatalf("server failure lost: %v, waited=%v", err, waited)
	}
	if err := q.ide.CanPurgeWorkspace(t.Context(), "workspace", root); err != nil {
		t.Fatalf("IDE reservation leaked: %v", err)
	}
	if err := q.native.CanPurgeConversation(t.Context(), "workspace", "main"); err != nil {
		t.Fatalf("native reservation leaked: %v", err)
	}
	q.wait = nil
	release, err := q.acquire(t.Context(), plan)
	if err != nil {
		t.Fatal(err)
	}
	release()
}

func TestProjectPurgeDerivesDefaultRootForUnpreparedThread(t *testing.T) {
	t.Parallel()
	q := newProjectPurgeQuiescer(t)
	projectRoot := filepath.Join(q.root, "projects", "workspace", "project")
	plan := agentconversation.ProjectPurgePlan{Project: api.Project{ID: "project", WorkspaceID: "workspace", RootPath: projectRoot}, Conversations: []string{"child"}, Threads: []api.Thread{{ID: "child", State: api.ThreadPreparing}}}
	roots, err := purgeIDERoots(q.root, plan)
	expected := filepath.Join(q.root, "threads", "workspace", "project", "child")
	if err != nil || len(roots) != 2 || roots[1] != expected {
		t.Fatalf("unprepared Thread directory=%v, err=%v", roots, err)
	}
	release, err := q.acquire(t.Context(), plan)
	if err != nil {
		t.Fatalf("unprepared Thread could not be stopped for deletion: %v", err)
	}
	release()
}
